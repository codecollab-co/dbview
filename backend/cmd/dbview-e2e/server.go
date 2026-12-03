//go:build e2e

package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/buildinfo"
)

type server struct {
	app   *app.App
	table map[string]method
	web   string // folder with the built frontend, or ""
	seq   atomic.Uint64
}

func isLoopbackHost(h string) bool {
	h = strings.Trim(h, "[]")
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// guard rejects anything that is not a local browser or test runner: a non-loopback peer, a Host
// header that is not loopback (DNS rebinding), or a cross-site Origin. It also answers CORS.
func (s *server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || !isLoopbackHost(peer) {
			http.Error(w, "loopback only", http.StatusForbidden)
			return
		}
		host := r.Host
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			host = h
		}
		if !isLoopbackHost(host) {
			http.Error(w, "loopback only", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !isLoopbackHost(u.Hostname()) {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /rpc/{method}", s.rpc)
	mux.HandleFunc("GET /events", s.events)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": buildinfo.Get().Version, "home": s.app.Home, "pid": os.Getpid()})
	})
	mux.HandleFunc("POST /e2e/reset", func(w http.ResponseWriter, r *http.Request) {
		if err := s.app.Reset(r.Context()); err != nil {
			writeError(w, app.ToErrorBody(err, ""))
			return
		}
		writeJSON(w, http.StatusOK, struct{}{})
	})
	if s.web != "" {
		mux.Handle("GET /", s.static())
	}
	return s.guard(mux)
}

// static serves the built frontend; unknown paths fall back to index.html (single-page app).
func (s *server) static() http.Handler {
	root := os.DirFS(s.web)
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if st, err := fs.Stat(root, p); err != nil || st.IsDir() {
			r.URL.Path = "/"
		}
		files.ServeHTTP(w, r)
	})
}

func statusFor(c errs.Code) int {
	switch c {
	case errs.InvalidArgument:
		return http.StatusBadRequest
	case errs.NotFound:
		return http.StatusNotFound
	case errs.Conflict:
		return http.StatusConflict
	case errs.Internal:
		return http.StatusInternalServerError
	}
	return http.StatusUnprocessableEntity
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, b app.ErrorBody) {
	writeJSON(w, statusFor(b.Code), map[string]any{"error": b})
}

func (s *server) rpc(w http.ResponseWriter, r *http.Request) {
	resp, eb := dispatch(r.Context(), s.table, r.PathValue("method"), r.Body)
	if eb != nil {
		writeError(w, *eb)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(resp) //nolint:gosec // resp is JSON the services produced, served as application/json
}

func (s *server) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	var names []string
	if q := r.URL.Query().Get("names"); q != "" {
		names = strings.Split(q, ",")
	}
	ch, cancel := s.app.Bus.Subscribe(names...)
	defer cancel()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	_, _ = fmt.Fprint(w, ": ready\n\n")
	fl.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			data, err := json.Marshal(ev)
			if err != nil {
				s.app.Log.Error("encode event", "event", ev.EventName(), "err", err)
				continue
			}
			if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", s.seq.Add(1), ev.EventName(), data); err != nil {
				return
			}
			fl.Flush()
		}
	}
}
