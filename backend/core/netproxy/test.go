package netproxy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
)

// DefaultTarget is what TestProxy reaches when no target is given: where driver jars come from.
const DefaultTarget = "https://repo1.maven.org/maven2/"

// Stage says how far a test got.
type Stage string

// The stages. Everything but StageOK has a Message that says what to change.
const (
	StageOK               Stage = "ok"
	StageProxyUnreachable Stage = "proxy_unreachable" // nothing listens at the proxy address
	StageProxyAuth        Stage = "proxy_auth"        // 407: user or password missing or wrong
	StageProxyRefused     Stage = "proxy_refused"     // the proxy answered with another error (403 and so on)
	StageTargetFailed     Stage = "target_failed"     // the proxy was reached, the target was not
)

// Result is the outcome of a test. A failed test is a result, not an error: it tells the user what is wrong.
type Result struct {
	OK    bool  `json:"ok"`
	Stage Stage `json:"stage"`
	// Message is one sentence for the user.
	Message string `json:"message"`
	Mode    Mode   `json:"mode"`
	// Proxy is the proxy used (host:port, or the address from the environment); empty when the request went direct.
	Proxy string `json:"proxy,omitempty"`
	// ViaProxy is false when the request went direct: mode off, a bypassed host, or no proxy in the environment.
	ViaProxy   bool   `json:"viaProxy"`
	Target     string `json:"target"`
	Status     int    `json:"status,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

// Tester runs a test. The zero value tests with the default transport and a 15 second limit.
type Tester struct {
	// Base is the transport to copy (tests give one that trusts their certificate). Nil means the default transport.
	Base    *http.Transport
	Timeout time.Duration
	// Now is the clock for DurationMs (default time.Now); tests that compare whole results give a fixed one.
	Now func() time.Time
}

// Test sends one HEAD request to target through cfg and says how it went. target must be an http or https URL.
func (t Tester) Test(ctx context.Context, cfg Config, target string) (out Result, _ error) {
	if target == "" {
		target = DefaultTarget
	}
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return Result{}, errs.New(errs.InvalidArgument, "The test target must be an http:// or https:// address without a user name.").WithDetail("field: target")
	}
	if err := cfg.Validate(); err != nil {
		return Result{}, err
	}
	now := t.Now
	if now == nil {
		now = time.Now
	}
	start := now()
	defer func() { out.DurationMs = now().Sub(start).Milliseconds() }()
	timeout := t.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var usedProxy atomic.Pointer[url.URL]
	tr := t.base().Clone()
	tr.Proxy = func(r *http.Request) (*url.URL, error) {
		p, err := cfg.Func()(r)
		usedProxy.Store(p)
		return p, err
	}
	defer tr.CloseIdleConnections()
	finish := func(r Result) (Result, error) {
		r.Mode, r.Target = cfg.Mode, target
		if p := usedProxy.Load(); p != nil {
			r.ViaProxy, r.Proxy = true, p.Host
		}
		return r, nil
	}

	// A proxy that nobody listens at is the commonest mistake, and Go reports it differently for http and https
	// targets, so look at it first.
	if cfg.Mode == Manual && !cfg.Bypasses(u.Hostname()) {
		d := net.Dialer{Timeout: min(timeout, 5*time.Second)}
		c, err := d.DialContext(ctx, "tcp", cfg.Addr())
		if err != nil {
			return finish(Result{Stage: StageProxyUnreachable, Proxy: cfg.Addr(), ViaProxy: true,
				Message: fmt.Sprintf("Cannot reach the proxy at %s (%s). Check the host and port, and that the proxy is running.", cfg.Addr(), dialReason(err))})
		}
		_ = c.Close()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodHead, target, nil)
	if err != nil {
		return Result{}, errs.Wrap(errs.InvalidArgument, "The test target is not a valid address.", err).WithDetail("field: target")
	}
	resp, err := (&http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		return finish(classify(cfg, err))
	}
	defer func() { _ = resp.Body.Close() }()
	r := Result{Status: resp.StatusCode}
	switch {
	case resp.StatusCode == http.StatusProxyAuthRequired:
		r.Stage, r.Message = StageProxyAuth, authMessage(cfg)
	case usedProxy.Load() != nil && resp.StatusCode >= 500:
		r.Stage, r.Message = StageTargetFailed, fmt.Sprintf("The proxy was reached, but %s did not answer properly (HTTP %d).", u.Host, resp.StatusCode)
	default:
		r.OK, r.Stage = true, StageOK
		r.Message = "Reached " + u.Host + " (HTTP " + fmt.Sprint(resp.StatusCode) + ")" + viaText(usedProxy.Load())
	}
	return finish(r)
}

func (t Tester) base() *http.Transport {
	if t.Base != nil {
		return t.Base
	}
	return http.DefaultTransport.(*http.Transport)
}

func viaText(p *url.URL) string {
	if p == nil {
		return " directly, without a proxy."
	}
	return " through the proxy " + p.Host + "."
}

func authMessage(c Config) string {
	if c.User == "" {
		return "The proxy asks for a user name and password. Enter the proxy user and password."
	}
	return "The proxy did not accept the user name and password. Check both."
}

// classify turns a transport error into a stage and a sentence.
func classify(c Config, err error) Result {
	text := err.Error()
	if c.Password != "" { // Go does not print the proxy password; make sure of it
		text = strings.ReplaceAll(text, c.Password.Reveal(), "***")
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return Result{Stage: StageTargetFailed, ViaProxy: c.Mode != Off, Message: "The request timed out. The proxy or the target does not answer."}
	case strings.Contains(text, "407"), reason(text) == http.StatusText(http.StatusProxyAuthRequired):
		return Result{Stage: StageProxyAuth, Message: authMessage(c)}
	case strings.Contains(text, "proxyconnect"):
		return Result{Stage: StageProxyUnreachable, Message: "Cannot reach the proxy: " + reason(text) + ". Check the host and port."}
	case c.Mode != Off && isProxyStatus(text):
		return Result{Stage: StageProxyRefused, Message: "The proxy refused the request: " + reason(text) + "."}
	}
	var tlsErr *tls.CertificateVerificationError
	if errors.As(err, &tlsErr) {
		return Result{Stage: StageTargetFailed, Message: "The certificate of the target is not trusted: " + reason(text) + ". A company proxy that inspects TLS needs its certificate installed on this computer."}
	}
	return Result{Stage: StageTargetFailed, Message: "The target could not be reached: " + reason(text) + "."}
}

// isProxyStatus matches the error Go gives when a proxy answers CONNECT with a status other than 200: only the status
// text, such as "Forbidden" (the code is dropped).
func isProxyStatus(text string) bool {
	last := reason(text)
	for code := 400; code < 600; code++ {
		if http.StatusText(code) == last {
			return true
		}
	}
	return false
}

// reason is the last part of a nested "Head https://x: proxyconnect tcp: dial tcp 1.2.3.4:1: connect: connection refused".
func reason(text string) string {
	if i := strings.LastIndex(text, ": "); i >= 0 {
		return text[i+2:]
	}
	return text
}

func dialReason(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	return reason(err.Error())
}
