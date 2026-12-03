// Package netproxy is how DBView's own HTTP traffic (driver downloads, AI providers) finds its way out: direct, through
// the proxy named by the environment, or through a proxy the user entered. Database connections are not HTTP and do not
// use it (they have their own SSH and cloud tunnels). The package depends on the core only: the settings, the secret
// store and the HTTP stack are handed in.
package netproxy

import (
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Mode says where the proxy comes from.
type Mode string

// The modes. System is the default, because that is what Go's HTTP client always did.
const (
	Off    Mode = "off"    // never use a proxy
	System Mode = "system" // HTTPS_PROXY, HTTP_PROXY and NO_PROXY of the process
	Manual Mode = "manual" // Host and Port below
)

// Config is the proxy setting as it is used. Password is never marshalled.
type Config struct {
	Mode     Mode          `json:"mode"`
	Host     string        `json:"host"`
	Port     int           `json:"port"`
	User     string        `json:"user"`
	Password domain.Secret `json:"-"`
	// Bypass lists hosts that are reached directly (manual mode); see Bypasses.
	Bypass []string `json:"bypass"`
}

// Validate checks that the config can be used. Off and system need nothing more.
func (c Config) Validate() error {
	bad := func(field, msg string) error {
		return errs.New(errs.InvalidArgument, msg).WithDetail("field: " + field)
	}
	switch c.Mode {
	case Off, System:
		return nil
	case Manual:
	default:
		return bad("proxy.mode", "The proxy mode must be off, system or manual.")
	}
	switch {
	case c.Host == "":
		return bad("proxy.host", "A manual proxy needs a host.")
	case strings.ContainsAny(c.Host, "/@ ?#"):
		return bad("proxy.host", "The proxy host is a name or address only, without http:// or a path.")
	case c.Port < 1 || c.Port > 65535:
		return bad("proxy.port", "A manual proxy needs a port between 1 and 65535.")
	case c.Password != "" && c.User == "":
		return bad("proxy.user", "A proxy password needs a proxy user.")
	}
	return nil
}

// Addr is host:port of a manual proxy.
func (c Config) Addr() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

// url is the proxy address with its credentials, as http.Transport wants it (it adds Proxy-Authorization itself,
// to CONNECT requests as well as plain ones).
func (c Config) url() *url.URL {
	u := &url.URL{Scheme: "http", Host: c.Addr()}
	if c.User != "" {
		u.User = url.UserPassword(c.User, c.Password.Reveal())
	}
	return u
}

// ParseBypass splits the proxy.bypass setting (commas or spaces) into entries.
func ParseBypass(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' })
}

// Bypasses says whether a request to host goes direct. Loopback never uses a proxy: a local Ollama or a database on
// this machine is not behind the company proxy. An entry is "*" (everything), an address, a CIDR range such as
// 10.0.0.0/8, "example.com" (that host and all its subdomains), or ".example.com" / "*.example.com" (subdomains only).
func (c Config) Bypasses(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	ip := net.ParseIP(host)
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || ip != nil && ip.IsLoopback() {
		return true
	}
	for _, e := range c.Bypass {
		e = strings.ToLower(strings.TrimSpace(e))
		switch {
		case e == "":
		case e == "*":
			return true
		case strings.Contains(e, "/"):
			if _, n, err := net.ParseCIDR(e); err == nil && ip != nil && n.Contains(ip) {
				return true
			}
		case strings.HasPrefix(e, "*."), strings.HasPrefix(e, "."):
			if strings.HasSuffix(host, "."+strings.TrimLeft(e, "*.")) {
				return true
			}
		case host == e, strings.HasSuffix(host, "."+e) && ip == nil:
			return true
		}
	}
	return false
}

// Func is the Proxy function for an http.Transport. It asks for the config at every request, so a change in the
// settings applies to the next request without a restart. A config that cannot be read or is incomplete fails the
// request with that reason, instead of quietly going direct past the proxy the user asked for.
func Func(source func() (Config, error)) func(*http.Request) (*url.URL, error) {
	return func(r *http.Request) (*url.URL, error) {
		c, err := source()
		if err != nil {
			return nil, err
		}
		return c.Func()(r)
	}
}

// Func is the Proxy function of one fixed config.
func (c Config) Func() func(*http.Request) (*url.URL, error) {
	return func(r *http.Request) (*url.URL, error) {
		switch c.Mode {
		case Off:
			return nil, nil
		case System:
			return http.ProxyFromEnvironment(r)
		}
		if err := c.Validate(); err != nil {
			return nil, err
		}
		if c.Bypasses(r.URL.Hostname()) {
			return nil, nil
		}
		return c.url(), nil
	}
}

// Transport returns a copy of base (nil means http.DefaultTransport) that follows source.
func Transport(base *http.Transport, source func() (Config, error)) *http.Transport {
	if base == nil {
		base = http.DefaultTransport.(*http.Transport)
	}
	t := base.Clone()
	t.Proxy = Func(source)
	return t
}

// NewClient is a client without an overall timeout (callers bound the request with a context) that follows source.
func NewClient(source func() (Config, error)) *http.Client {
	return &http.Client{Transport: Transport(nil, source)}
}
