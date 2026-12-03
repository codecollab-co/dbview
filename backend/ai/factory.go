package ai

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Options are the per-provider settings kept as JSON next to the record. They
// never hold a key.
type Options struct {
	// Effort is the default thinking effort for Claude models.
	Effort Effort `json:"effort,omitempty"`
	// Thinking is "" (adaptive where the model supports it) or "off".
	Thinking string `json:"thinking,omitempty"`
	// MaxTokens is the output ceiling per call (default DefaultMaxTokens).
	MaxTokens int `json:"maxTokens,omitempty"`
	// MaxRetries counts retries after the first try: 0 means the default (3), -1 means none.
	MaxRetries int `json:"maxRetries,omitempty"`
	// IdleTimeoutSec ends a stream that sends nothing for this long (default 120).
	IdleTimeoutSec int `json:"idleTimeoutSec,omitempty"`
	// HeaderTimeoutSec limits the wait for the first response header (default 60).
	HeaderTimeoutSec int `json:"headerTimeoutSec,omitempty"`
	// AuthHeader is "bearer" (default) or "api-key" (Azure OpenAI) for openai-compatible servers.
	AuthHeader string `json:"authHeader,omitempty"`
	// QueryParams are added to every URL, for example {"api-version": "2024-10-21"} on Azure.
	QueryParams map[string]string `json:"queryParams,omitempty"`
	// MaxTokensField is "max_tokens" or "max_completion_tokens" for openai-compatible servers.
	// The default is the second for api.openai.com and the first elsewhere.
	MaxTokensField string `json:"maxTokensField,omitempty"`
}

func (o Options) retries() int {
	switch {
	case o.MaxRetries < 0:
		return 0
	case o.MaxRetries == 0:
		return DefaultMaxRetries
	}
	return o.MaxRetries
}

func (o Options) idle() time.Duration { return time.Duration(o.IdleTimeoutSec) * time.Second }

// Validate checks the options a user typed.
func (o Options) Validate() error {
	bad := func(field, msg string) error {
		return errs.New(errs.InvalidArgument, msg).WithDetail("field: " + field)
	}
	switch {
	case !o.Effort.Valid():
		return bad("effort", "Effort must be low, medium, high, xhigh or max.")
	case o.Thinking != "" && o.Thinking != "off":
		return bad("thinking", `Thinking must be empty or "off".`)
	case o.MaxTokens < 0 || o.MaxTokens > 1_000_000:
		return bad("maxTokens", "The output limit must be between 0 and 1,000,000.")
	case o.MaxRetries > 10:
		return bad("maxRetries", "At most 10 retries.")
	case o.IdleTimeoutSec < 0 || o.HeaderTimeoutSec < 0:
		return bad("timeout", "Timeouts cannot be negative.")
	case o.AuthHeader != "" && o.AuthHeader != "bearer" && o.AuthHeader != "api-key":
		return bad("authHeader", `The auth header must be "bearer" or "api-key".`)
	case o.MaxTokensField != "" && o.MaxTokensField != "max_tokens" && o.MaxTokensField != "max_completion_tokens":
		return bad("maxTokensField", `Use "max_tokens" or "max_completion_tokens".`)
	}
	return nil
}

// ProviderConfig is a saved provider. It holds no key: that is in the secret
// store under SecretRef, and every surface shows only HasKey.
type ProviderConfig struct {
	ID           string       `json:"id"`
	Kind         ProviderKind `json:"kind"`
	Name         string       `json:"name"`
	BaseURL      string       `json:"baseUrl,omitempty"`
	DefaultModel string       `json:"defaultModel,omitempty"`
	SecretRef    string       `json:"-"`
	HasKey       bool         `json:"hasKey"`
	Options      Options      `json:"options"`
	// IsLocal is true when the server runs on this machine, so prompts never leave it.
	IsLocal   bool      `json:"isLocal"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Validate checks a config before it is saved.
func (c ProviderConfig) Validate() error {
	bad := func(field, msg string) error {
		return errs.New(errs.InvalidArgument, msg).WithDetail("field: " + field)
	}
	if strings.TrimSpace(c.Name) == "" {
		return bad("name", "The provider needs a name.")
	}
	if len([]rune(c.Name)) > 100 {
		return bad("name", "The provider name is too long.")
	}
	if !c.Kind.Valid() {
		return bad("kind", "The kind must be anthropic, openai-compatible or gemini.")
	}
	if c.Kind == KindOpenAICompatible && strings.TrimSpace(c.BaseURL) == "" {
		return bad("baseUrl", "An OpenAI-compatible provider needs a base URL.")
	}
	if c.BaseURL != "" {
		u, err := url.Parse(c.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return bad("baseUrl", "The base URL must start with http:// or https://.")
		}
		if u.User != nil {
			return bad("baseUrl", "Put the key in the key field, not in the URL.")
		}
	}
	return c.Options.Validate()
}

// LooksLocal reports whether a base URL points at this machine.
func LooksLocal(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1", "0.0.0.0":
		return true
	}
	return false
}

// keyRequired says whether a provider cannot work without a key. Local
// OpenAI-compatible servers (Ollama, LM Studio) usually take none.
func (c ProviderConfig) keyRequired() bool {
	return c.Kind != KindOpenAICompatible || !c.IsLocal
}

// NewProvider builds the provider for a config and its key (empty when none).
func NewProvider(c ProviderConfig, key domain.Secret) (Provider, error) {
	return NewProviderVia(c, key, nil)
}

// NewProviderVia is NewProvider with the proxy function of its HTTP transport. Nil keeps the default (the proxy of the environment).
func NewProviderVia(c ProviderConfig, key domain.Secret, proxy func(*http.Request) (*url.URL, error)) (Provider, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if key.Empty() && c.keyRequired() {
		return nil, errs.New(errs.AuthFailed, "No API key is saved for this provider.").WithHint("Add the key in the provider settings.")
	}
	hc := newHTTPClient(time.Duration(c.Options.HeaderTimeoutSec)*time.Second, proxy)
	switch c.Kind {
	case KindAnthropic:
		return newAnthropic(c.BaseURL, key.Reveal(), c.Options, hc), nil
	case KindOpenAICompatible:
		return newOpenAI(c.BaseURL, key.Reveal(), c.Options, hc), nil
	default:
		return newGemini(c.BaseURL, key.Reveal(), c.Options, hc), nil
	}
}

// withQuery adds the configured query parameters to a URL.
func withQuery(raw string, extra map[string]string) string {
	if len(extra) == 0 {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	for k, v := range extra {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func setAuth(req *http.Request, o Options, key string) {
	if key == "" {
		return
	}
	if o.AuthHeader == "api-key" {
		req.Header.Set("api-key", key)
		return
	}
	req.Header.Set("Authorization", "Bearer "+key)
}
