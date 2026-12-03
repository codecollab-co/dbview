//go:build e2e

// Command dbview-e2e is the test-only HTTP adapter over the same services the desktop app binds.
// It builds only with -tags e2e. See _design_docs/09-e2e-adapter-contract.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
	"github.com/codecollab-co/dbview/secret"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "dbview-e2e:", err)
		os.Exit(1)
	}
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:55447", "listen address; must be a loopback IP")
	home := flag.String("home", "", "data folder; default a new temp folder that is removed on exit")
	web := flag.String("web", "", "folder with the built frontend to serve (optional)")
	lim := app.DefaultLimits()
	flag.IntVar(&lim.Prefetch, "prefetch", lim.Prefetch, "rows read beyond the highest row asked for (tests lower it)")
	flag.IntVar(&lim.MaxBuffered, "max-buffered", lim.MaxBuffered, "rows kept per result before the oldest are dropped (tests lower it)")
	flag.DurationVar(&lim.IdleTimeout, "idle-timeout", lim.IdleTimeout, "close a streamed cursor nobody asks about after this long")
	flag.Parse()

	host, _, err := net.SplitHostPort(*addr)
	if err != nil || !isLoopbackHost(host) {
		return fmt.Errorf("-addr %q is not a loopback address; this adapter never listens on the network", *addr)
	}
	dir := *home
	if dir == "" {
		if dir, err = os.MkdirTemp("", "dbview-e2e-"); err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(dir) }()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	a, err := app.OpenWith(ctx, app.Options{Home: dir, Secrets: secret.NewMemory(), Log: log, Limits: &lim})
	if err != nil {
		return err
	}
	a.StartHeartbeat(ctx)
	a.StartApprovalWatch(ctx)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		_ = a.Close()
		return err
	}
	s := &server{app: a, table: buildTable(api.New(a).Map()), web: *web}
	srv := &http.Server{Handler: s.routes(), BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 10 * time.Second}
	fmt.Printf("dbview-e2e ready http://%s home=%s\n", ln.Addr(), dir)

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err = <-errc:
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = srv.Shutdown(sctx)
	}
	closeErr := a.Close()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return errors.Join(err, closeErr)
}
