package jdbc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
)

// Source is a driver jar on Maven Central. SHA256 is pinned here, and was
// checked against the checksum Maven Central publishes, so a changed file is refused.
type Source struct {
	Group, Artifact, Version string
	SHA256                   string
}

const mavenCentral = "https://repo1.maven.org/maven2"

// URL is where the jar is downloaded from.
func (s Source) URL() string {
	return fmt.Sprintf("%s/%s/%s/%s/%s-%s.jar", mavenCentral, strings.ReplaceAll(s.Group, ".", "/"), s.Artifact, s.Version, s.Artifact, s.Version)
}

func (s Spec) missingDriver(dir string) error {
	e := errs.Newf(errs.DriverMissing, "The JDBC driver for %s is not installed.", s.Type.Name).WithNextAction("install_driver")
	if s.Source != nil {
		return e.WithHint(fmt.Sprintf("Install it from %s, or put the vendor's JDBC jar in %s.", s.Source.URL(), filepath.Join(dir, s.DriverID)))
	}
	return e.WithHint("Put the vendor's JDBC jar in " + filepath.Join(dir, s.DriverID) + ".")
}

// InstallDriver downloads the driver jar of s into the drivers folder unless a jar is already there.
// The download is verified against the pinned SHA-256 before it is moved into place.
func (b *Bridge) InstallDriver(ctx context.Context, s Spec) error {
	return b.InstallDriverProgress(ctx, s, nil)
}

// SetHTTPClient sets the client driver downloads use (default http.DefaultClient). The app gives it the one that
// follows the proxy settings.
func (b *Bridge) SetHTTPClient(c *http.Client) {
	b.mu.Lock()
	b.httpc = c
	b.mu.Unlock()
}

func (b *Bridge) client() *http.Client {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.httpc != nil {
		return b.httpc
	}
	return http.DefaultClient
}

// InstallDriverProgress is InstallDriver that reports how many bytes of how many (total is -1 when unknown) arrived.
func (b *Bridge) InstallDriverProgress(ctx context.Context, s Spec, progress func(done, total int64)) error {
	if s.Source == nil {
		return errs.Newf(errs.NotSupported, "%s has no download source; the vendor's jar must be added by hand.", s.Type.Name)
	}
	dir := filepath.Join(b.driversDir(), s.DriverID)
	if found, _ := b.jarDir(s.DriverID); found != dir {
		return nil // the legacy folder already has it
	}
	if jars, _ := filepath.Glob(filepath.Join(dir, "*.jar")); len(jars) > 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return errs.Wrap(errs.Internal, "The drivers folder cannot be created.", err).WithDetail(dir)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Source.URL(), nil)
	if err != nil {
		return errs.From(err)
	}
	resp, err := b.client().Do(req) // #nosec G107 -- a fixed Maven Central URL built from the spec
	if err != nil {
		return errs.Wrap(errs.ConnFailed, "The driver download failed.", err).WithDetail(s.Source.URL())
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return errs.Newf(errs.ConnFailed, "The driver download failed with HTTP %d.", resp.StatusCode).WithDetail(s.Source.URL())
	}
	tooBig := errs.Newf(errs.InvalidArgument, "The driver download is larger than %d MB, so it was refused.", MaxJarBytes>>20).WithDetail(s.Source.URL())
	if resp.ContentLength > MaxJarBytes {
		return tooBig
	}
	tmp, err := os.CreateTemp(dir, "download-*.part")
	if err != nil {
		return errs.Wrap(errs.Internal, "The driver cannot be saved.", err).WithDetail(dir)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	h := sha256.New()
	dst := io.MultiWriter(tmp, h)
	if progress != nil {
		dst = &countWriter{w: dst, total: resp.ContentLength, fn: progress}
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, MaxJarBytes+1)) // one byte over the cap shows the body is too big
	if err != nil {
		_ = tmp.Close()
		return errs.Wrap(errs.ConnFailed, "The driver download was interrupted.", err)
	}
	if n > MaxJarBytes {
		_ = tmp.Close()
		return tooBig
	}
	if err := tmp.Close(); err != nil {
		return errs.From(err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != s.Source.SHA256 {
		return errs.New(errs.Internal, "The downloaded driver does not match its pinned checksum and was discarded.").
			WithDetail(fmt.Sprintf("want %s, got %s", s.Source.SHA256, got))
	}
	final := filepath.Join(dir, fmt.Sprintf("%s-%s.jar", s.Source.Artifact, s.Source.Version))
	if err := os.Rename(tmp.Name(), final); err != nil {
		return errs.Wrap(errs.Internal, "The driver cannot be saved.", err).WithDetail(final)
	}
	return nil
}

// countWriter reports the bytes written so far.
type countWriter struct {
	w     io.Writer
	done  int64
	total int64
	fn    func(done, total int64)
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.done += int64(n)
	c.fn(c.done, c.total)
	return n, err
}
