package fixbackend_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/driver/jdbc"
	"github.com/codecollab-co/dbview/internal/app/drivercat"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/store"
)

// roundTrip is a fake network: every request goes to fn and is recorded.
type roundTrip struct {
	mu   sync.Mutex
	urls []string
	fn   func(*http.Request) (*http.Response, error)
}

func (r *roundTrip) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.urls = append(r.urls, req.URL.String())
	r.mu.Unlock()
	return r.fn(req)
}

func reply(status int, body []byte) func(*http.Request) (*http.Response, error) {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Header: http.Header{}}, nil
	}
}

type downloadRig struct {
	svc    *drivercat.Service
	engine *task.Engine
	dir    string
	net    *roundTrip
}

// newDownloadRig builds the driver service over a task engine and a bridge whose HTTP client is the fake network. The
// Oracle spec points at a pinned checksum of the fake jar, so a download of other bytes must be refused.
func newDownloadRig(t *testing.T, pinned []byte) *downloadRig {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	engine := task.New(db.Tasks(), &testkit.SeqIDs{}, time.Now, task.Options{})
	dir := filepath.Join(t.TempDir(), "drivers")
	bridge := jdbc.NewBridge(jdbc.Config{DriversDir: dir})
	rt := &roundTrip{}
	bridge.SetHTTPClient(&http.Client{Transport: rt})
	sum := sha256.Sum256(pinned)
	spec := jdbc.Oracle
	spec.Source = &jdbc.Source{Group: "com.example.fake", Artifact: "fakejdbc", Version: "1.0", SHA256: hex.EncodeToString(sum[:])}
	return &downloadRig{svc: drivercat.New(bridge, engine, []jdbc.Spec{spec}), engine: engine, dir: filepath.Join(dir, spec.DriverID), net: rt}
}

func (r *downloadRig) download(t *testing.T) task.Task {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tk, err := r.svc.Download(ctx, "oracle", true)
	if err != nil {
		t.Fatal(err)
	}
	done, err := r.engine.Wait(ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	return done
}

func (r *downloadRig) leftovers(t *testing.T) []string {
	t.Helper()
	entries, _ := os.ReadDir(r.dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

var fakeJarBytes = append([]byte("PK\x03\x04"), bytes.Repeat([]byte("jar "), 5000)...)

func TestDriverDownloadChecksumMatches(t *testing.T) {
	r := newDownloadRig(t, fakeJarBytes)
	r.net.fn = reply(200, fakeJarBytes)
	tk := r.download(t)
	if tk.State != task.Succeeded {
		t.Fatalf("%s: %+v", tk.State, tk.Error)
	}
	if want := "https://repo1.maven.org/maven2/com/example/fake/fakejdbc/1.0/fakejdbc-1.0.jar"; len(r.net.urls) != 1 || r.net.urls[0] != want {
		t.Fatalf("requested %v, want %s", r.net.urls, want)
	}
	got, err := os.ReadFile(filepath.Join(r.dir, "fakejdbc-1.0.jar")) //nolint:gosec // a path of this test's own temporary folder
	if err != nil || !bytes.Equal(got, fakeJarBytes) {
		t.Fatalf("the jar is not in place: %v", err)
	}
	if names := r.leftovers(t); len(names) != 1 {
		t.Fatalf("leftover files: %v", names)
	}
	if tk.Progress.Bytes != int64(len(fakeJarBytes)) {
		t.Fatalf("progress %+v, want %d bytes", tk.Progress, len(fakeJarBytes))
	}
	entries, _, _ := r.svc.List()
	for _, e := range entries {
		if e.ID == "oracle" && (e.State != drivercat.Ready || len(e.Files) != 1) {
			t.Fatalf("after the download: %+v", e)
		}
	}
	// A second download finds the jar and fetches nothing.
	if tk = r.download(t); tk.State != task.Succeeded || len(r.net.urls) != 1 {
		t.Fatalf("second download: %s, %d requests", tk.State, len(r.net.urls))
	}
}

func TestDriverDownloadChecksumMismatchIsRefusedAndDiscarded(t *testing.T) {
	r := newDownloadRig(t, fakeJarBytes)
	r.net.fn = reply(200, append([]byte("PK\x03\x04"), "tampered"...))
	tk := r.download(t)
	if tk.State != task.Failed || tk.Error == nil || !strings.Contains(tk.Error.Message, "checksum") {
		t.Fatalf("%s: %+v", tk.State, tk.Error)
	}
	if names := r.leftovers(t); len(names) != 0 {
		t.Fatalf("a refused download left %v behind", names)
	}
	entries, _, _ := r.svc.List()
	for _, e := range entries {
		if e.ID == "oracle" && e.State != drivercat.DriverMissing {
			t.Fatalf("the driver must still be missing: %+v", e)
		}
	}
}

func TestDriverDownloadNetworkAndServerErrors(t *testing.T) {
	r := newDownloadRig(t, fakeJarBytes)
	r.net.fn = func(*http.Request) (*http.Response, error) { return nil, errors.New("dial tcp: no route to host") }
	tk := r.download(t)
	if tk.State != task.Failed || tk.Error == nil || tk.Error.Code != errs.ConnFailed || !strings.Contains(tk.Error.Message, "download failed") {
		t.Fatalf("network error: %s %+v", tk.State, tk.Error)
	}
	r.net.fn = reply(404, []byte("not found"))
	if tk = r.download(t); tk.State != task.Failed || tk.Error == nil || !strings.Contains(tk.Error.Message, "HTTP 404") {
		t.Fatalf("HTTP 404: %s %+v", tk.State, tk.Error)
	}
	// A connection that breaks half way is an error too, and leaves no partial jar.
	r.net.fn = func(*http.Request) (*http.Response, error) {
		body := io.MultiReader(bytes.NewReader(fakeJarBytes[:100]), errReader{})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(body), ContentLength: int64(len(fakeJarBytes)), Header: http.Header{}}, nil
	}
	if tk = r.download(t); tk.State != task.Failed || tk.Error == nil || !strings.Contains(tk.Error.Message, "interrupted") {
		t.Fatalf("cut connection: %s %+v", tk.State, tk.Error)
	}
	if names := r.leftovers(t); len(names) != 0 {
		t.Fatalf("failed downloads left %v behind", names)
	}
	// Without approval nothing is queued and nothing is requested.
	before := len(r.net.urls)
	if _, err := r.svc.Download(context.Background(), "oracle", false); errs.CodeOf(err) != errs.NeedsApproval || len(r.net.urls) != before {
		t.Fatalf("unapproved: %v", err)
	}
}

// A download has the same size cap as an upload: a Content-Length over it is refused unread, and a body of unknown
// length is cut one byte past the cap. Nothing is left behind.
func TestDriverDownloadSizeCap(t *testing.T) {
	r := newDownloadRig(t, fakeJarBytes)
	r.net.fn = func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(errReader{}), ContentLength: jdbc.MaxJarBytes + 1, Header: http.Header{}}, nil
	}
	tk := r.download(t)
	if tk.State != task.Failed || tk.Error == nil || !strings.Contains(tk.Error.Message, "larger than 256 MB") {
		t.Fatalf("a declared size over the cap: %s %+v", tk.State, tk.Error)
	}
	r.net.fn = func(*http.Request) (*http.Response, error) {
		body := io.NopCloser(io.LimitReader(zeroReader{}, jdbc.MaxJarBytes+1<<20))
		return &http.Response{StatusCode: 200, Body: body, ContentLength: -1, Header: http.Header{}}, nil
	}
	tk = r.download(t)
	if tk.State != task.Failed || tk.Error == nil || !strings.Contains(tk.Error.Message, "larger than 256 MB") {
		t.Fatalf("a stream over the cap: %s %+v", tk.State, tk.Error)
	}
	if names := r.leftovers(t); len(names) != 0 {
		t.Fatalf("refused downloads left %v behind", names)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("connection reset by peer") }
