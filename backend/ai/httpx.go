package ai

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
)

// Transport defaults. All can be changed in the provider options.
const (
	DefaultMaxRetries  = 3
	DefaultIdleTimeout = 120 * time.Second
	DefaultHeaderWait  = 60 * time.Second
	defaultBaseDelay   = 500 * time.Millisecond
	defaultMaxDelay    = 30 * time.Second
	maxErrorBody       = 64 << 10
)

// RetryPolicy retries a request that failed before any body arrived: network
// errors, 408, 429 and 5xx. A Retry-After longer than MaxDelay is not waited
// for; the error is returned so the caller can decide.
type RetryPolicy struct {
	MaxRetries int
	BaseDelay  time.Duration
	MaxDelay   time.Duration
	// Sleep waits for d or until ctx ends. Tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error
}

func (p RetryPolicy) withDefaults() RetryPolicy {
	if p.BaseDelay <= 0 {
		p.BaseDelay = defaultBaseDelay
	}
	if p.MaxDelay <= 0 {
		p.MaxDelay = defaultMaxDelay
	}
	if p.Sleep == nil {
		p.Sleep = sleepCtx
	}
	return p
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// backoff is BaseDelay * 2^attempt with up to 25% jitter, capped at MaxDelay.
func (p RetryPolicy) backoff(attempt int) time.Duration {
	d := p.BaseDelay << min(attempt, 10)
	if d > p.MaxDelay || d <= 0 {
		d = p.MaxDelay
	}
	return d - time.Duration(rand.Int64N(int64(d)/4+1)) //nolint:gosec // jitter, not security
}

// do sends the request built by mk until it succeeds or the policy gives up.
// A 2xx response is returned open; every other outcome is an *errs.Error.
func (p RetryPolicy) do(ctx context.Context, client *http.Client, provider string, redact []string, mk func() (*http.Request, error)) (*http.Response, error) {
	p = p.withDefaults()
	for attempt := 0; ; attempt++ {
		req, err := mk()
		if err != nil {
			return nil, errs.Wrap(errs.Internal, "Could not build the request to the AI provider.", err)
		}
		resp, err := client.Do(req.WithContext(ctx)) //nolint:gosec // URL comes from the user's own provider settings
		var apiErr *errs.Error
		var wait time.Duration
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return nil, ctxError(ctx, err)
			}
			apiErr = errs.Wrap(errs.AIProviderError, provider+" could not be reached.", err).
				WithDetail(scrub(err.Error(), redact...)).WithHint("Check the base URL and your network.").AsRetryable()
		case resp.StatusCode/100 == 2:
			return resp, nil
		default:
			body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
			_ = resp.Body.Close()
			apiErr = statusError(provider, resp.StatusCode, string(body), resp.Header.Get("Retry-After"), redact)
			wait = retryAfter(resp.Header.Get("Retry-After"))
		}
		if !apiErr.Retryable || attempt >= p.MaxRetries {
			return nil, apiErr
		}
		if wait > p.MaxDelay {
			return nil, apiErr // the provider asked for a long wait; do not hide it behind a retry
		}
		if wait == 0 {
			wait = p.backoff(attempt)
		}
		if err := p.Sleep(ctx, wait); err != nil {
			return nil, ctxError(ctx, err)
		}
	}
}

// retryAfter reads a Retry-After header in seconds (the HTTP-date form is rare for APIs).
func retryAfter(h string) time.Duration {
	if s, err := strconv.ParseFloat(strings.TrimSpace(h), 64); err == nil && s > 0 {
		return time.Duration(s * float64(time.Second))
	}
	return 0
}

// statusError maps an HTTP failure to the shared error codes. The provider's
// own message is shown (scrubbed of keys); it never contains request headers.
func statusError(provider string, status int, body, retryAfterHeader string, redact []string) *errs.Error {
	msg := scrub(providerMessage(body), redact...)
	if len(msg) > 400 {
		msg = msg[:400] + "..."
	}
	detail := fmt.Sprintf("%s returned HTTP %d", provider, status)
	switch {
	case status == http.StatusTooManyRequests:
		e := errs.Newf(errs.AIRateLimited, "%s is rate limiting requests.", provider).WithDetail(detail + ": " + msg).AsRetryable()
		if retryAfterHeader != "" {
			e = e.WithHint("The provider asks to retry after " + retryAfterHeader + " seconds.")
		}
		return e
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return errs.Newf(errs.AIProviderError, "%s rejected the API key or the request: %s", provider, msg).WithDetail(detail).
			WithHint("Check the API key and that it may use this model.")
	case status == http.StatusNotFound:
		return errs.Newf(errs.AIProviderError, "%s does not know that model or endpoint: %s", provider, msg).WithDetail(detail).
			WithHint("Check the model name and the base URL.")
	case status == http.StatusRequestTimeout || status >= 500 || status == 529:
		return errs.Newf(errs.AIProviderError, "%s had a server problem: %s", provider, msg).WithDetail(detail).AsRetryable()
	}
	return errs.Newf(errs.AIProviderError, "%s refused the request: %s", provider, msg).WithDetail(detail)
}

// providerMessage digs the human message out of the common JSON error shapes
// ({"error":{"message":..}}, {"error":".."}, {"message":..}); otherwise the raw text.
func providerMessage(body string) string {
	body = strings.TrimSpace(body)
	for _, key := range []string{`"message"`, `"error"`} {
		if i := strings.Index(body, key); i >= 0 {
			rest := strings.TrimLeft(body[i+len(key):], " :")
			if strings.HasPrefix(rest, `"`) {
				if j := strings.Index(rest[1:], `"`); j >= 0 {
					return rest[1 : j+1]
				}
			}
		}
	}
	return body
}

// ctxError maps a cancelled or timed-out context to the shared codes.
func ctxError(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); errors.Is(cause, errIdle) {
		return errs.Wrap(errs.Timeout, "The AI provider stopped sending data.", err).AsRetryable()
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errs.Wrap(errs.Timeout, "The AI request timed out.", err).AsRetryable()
	}
	return errs.Wrap(errs.Cancelled, "The AI request was cancelled.", err)
}

var errIdle = errors.New("idle timeout")

// watchdog cancels a stream that has gone quiet.
type watchdog struct {
	t *time.Timer
	d time.Duration
}

func newWatchdog(cancel context.CancelCauseFunc, d time.Duration) *watchdog {
	return &watchdog{d: d, t: time.AfterFunc(d, func() { cancel(errIdle) })}
}

func (w *watchdog) touch() { w.t.Reset(w.d) }
func (w *watchdog) stop()  { w.t.Stop() }

// runStream is the shared scaffold for provider streams. run does the call and
// reports events through emit (which returns false once the caller has gone;
// emit(nil) only keeps the idle watchdog alive).
// A returned error becomes the final ErrorEvent.
func runStream(ctx context.Context, idle time.Duration, run func(ctx context.Context, emit func(Event) bool) error) <-chan Event {
	if idle <= 0 {
		idle = DefaultIdleTimeout
	}
	ch := make(chan Event, 32)
	go func() {
		defer close(ch)
		sctx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		wd := newWatchdog(cancel, idle)
		defer wd.stop()
		var terminal atomic.Bool
		emit := func(ev Event) bool {
			wd.touch()
			if ev == nil {
				return true
			}
			switch ev.(type) {
			case DoneEvent, ErrorEvent:
				terminal.Store(true)
			}
			select {
			case ch <- ev:
				return true
			case <-sctx.Done():
				return false
			}
		}
		if err := run(sctx, emit); err != nil && !terminal.Load() {
			if sctx.Err() != nil {
				err = ctxError(sctx, err)
			}
			select {
			case ch <- ErrorEvent{Err: errs.From(err)}:
			case <-ctx.Done():
			}
		}
	}()
	return ch
}

// sseLines yields the data payloads of a server-sent-events body, skipping
// comments and event names. It stops at the end of the body or at [DONE].
func sseLines(r io.Reader, fn func(data []byte) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for sc.Scan() {
		line := sc.Bytes()
		data, ok := bytes.CutPrefix(line, []byte("data:"))
		if !ok {
			continue
		}
		data = bytes.TrimSpace(data)
		if len(data) == 0 {
			continue
		}
		if string(data) == "[DONE]" {
			return nil
		}
		if err := fn(data); err != nil {
			return err
		}
	}
	return sc.Err()
}

// Result is a whole model reply gathered from a stream.
type Result struct {
	Text    string
	Done    DoneEvent
	Calls   []ToolUseBlock
	Thought string
}

// Collect drains a stream, forwarding every event to on (may be nil), and
// returns the final reply or the stream's error.
func Collect(ch <-chan Event, on func(Event)) (Result, error) {
	var r Result
	for ev := range ch {
		if on != nil {
			on(ev)
		}
		switch e := ev.(type) {
		case TextEvent:
			r.Text += e.Text
		case ThinkingEvent:
			r.Thought += e.Text
		case ToolCallEvent:
			r.Calls = append(r.Calls, e.Call)
		case DoneEvent:
			r.Done = e
			return r, nil
		case ErrorEvent:
			return r, e.Err
		}
	}
	return r, errs.New(errs.Cancelled, "The AI request was cancelled.")
}

// newHTTPClient builds the client providers use: a header deadline so a dead
// server fails fast, and no overall timeout (streams are bounded by the idle watchdog).
func newHTTPClient(headerWait time.Duration, proxy func(*http.Request) (*url.URL, error)) *http.Client {
	if headerWait <= 0 {
		headerWait = DefaultHeaderWait
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = headerWait
	if proxy != nil {
		tr.Proxy = proxy
	}
	return &http.Client{Transport: tr}
}
