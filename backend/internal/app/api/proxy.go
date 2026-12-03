package api

import (
	"context"
	"net/url"
	"os"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/netproxy"
)

// ProxyView is the saved proxy setting. The password is never returned, only whether one is kept.
type ProxyView struct {
	netproxy.View
	// System is what mode "system" would use: the proxy variables of the process, with any password hidden.
	System SystemProxy `json:"system"`
}

// SystemProxy is the proxy environment of the process.
type SystemProxy struct {
	HTTP    string `json:"http"`
	HTTPS   string `json:"https"`
	NoProxy string `json:"noProxy"`
}

func systemProxy() SystemProxy {
	first := func(names ...string) string {
		for _, n := range names {
			if v := os.Getenv(n); v != "" {
				return v
			}
		}
		return ""
	}
	return SystemProxy{
		HTTP:    redact(first("HTTP_PROXY", "http_proxy")),
		HTTPS:   redact(first("HTTPS_PROXY", "https_proxy")),
		NoProxy: first("NO_PROXY", "no_proxy"),
	}
}

// redact hides the password of a proxy URL.
func redact(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.User != nil {
		return u.Redacted()
	}
	return strings.TrimSpace(raw)
}

func (s *SettingsService) proxyView(ctx context.Context) (ProxyView, error) {
	v, err := s.a.Proxy.View(ctx)
	return ProxyView{View: v, System: systemProxy()}, err
}

// GetProxy returns the proxy setting.
func (s *SettingsService) GetProxy(ctx context.Context, _ Empty) (ProxyView, error) {
	return do(ctx, s.a, "SettingsService.GetProxy", func(ctx context.Context) (ProxyView, error) { return s.proxyView(ctx) })
}

// ProxyInput holds the fields to change; a missing field keeps its saved value. Password sets the proxy password
// (empty is refused: use ClearPassword to remove it); it goes to the system keychain and nowhere else.
type ProxyInput struct {
	Mode          *netproxy.Mode `json:"mode,omitempty"`
	Host          *string        `json:"host,omitempty"`
	Port          *int           `json:"port,omitempty"`
	User          *string        `json:"user,omitempty"`
	Bypass        *string        `json:"bypass,omitempty"`
	Password      *string        `json:"password,omitempty"`
	ClearPassword bool           `json:"clearPassword,omitempty"`
}

func (in ProxyInput) update() netproxy.Update {
	u := netproxy.Update{Mode: in.Mode, Host: in.Host, Port: in.Port, User: in.User, Bypass: in.Bypass, ClearPassword: in.ClearPassword}
	if in.Password != nil {
		pw := domain.Secret(*in.Password)
		u.Password = &pw
	}
	return u
}

// SetProxyRequest changes the proxy setting.
type SetProxyRequest struct {
	ProxyInput
}

// SetProxy checks the whole result first (INVALID_ARGUMENT names the field) and then stores it, so a wrong value
// changes nothing. It returns the saved setting. The change applies to the next request, without a restart.
func (s *SettingsService) SetProxy(ctx context.Context, req SetProxyRequest) (ProxyView, error) {
	return do(ctx, s.a, "SettingsService.SetProxy", func(ctx context.Context) (ProxyView, error) {
		if _, err := s.a.Proxy.Update(ctx, req.update()); err != nil {
			return ProxyView{}, err
		}
		return s.proxyView(ctx)
	})
}

// TestProxyRequest tests the saved setting, or the saved setting with the given fields on top (nothing is saved), so
// the form can be tried before it is stored. Target defaults to Maven Central, where driver jars come from.
type TestProxyRequest struct {
	ProxyInput
	Target string `json:"target,omitempty"`
}

// TestProxy sends one HEAD request to the target through the proxy and says how far it got: stage ok, proxy_unreachable,
// proxy_auth, proxy_refused or target_failed, with a sentence that says what to change. A failed test is a normal
// result with ok false; INVALID_ARGUMENT is only for input that cannot be tested (an incomplete manual proxy, a target
// that is not an http or https address). It takes up to 15 seconds.
func (s *SettingsService) TestProxy(ctx context.Context, req TestProxyRequest) (netproxy.Result, error) {
	return do(ctx, s.a, "SettingsService.TestProxy", func(ctx context.Context) (netproxy.Result, error) {
		cfg, err := s.a.Proxy.Merge(ctx, req.update())
		if err != nil {
			return netproxy.Result{}, err
		}
		return netproxy.Tester{}.Test(ctx, cfg, req.Target)
	})
}
