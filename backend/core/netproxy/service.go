package netproxy

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/settings"
)

// PasswordRef is where the proxy password is kept in the secret store when the service has no scope. It is what
// versions before the scoped reference wrote, and it is shared by every data folder on the machine.
const PasswordRef = "proxy/password"

// cacheFor is how long a read config is reused. It keeps a request from reading the database and the keychain, and
// still lets a change made by another process (the CLI) reach a running app within seconds.
const cacheFor = 5 * time.Second

// Prefs is the part of the settings service the proxy uses.
type Prefs interface {
	Get(ctx context.Context, name string) (settings.Entry, error)
	Set(ctx context.Context, name, raw string) (settings.Entry, error)
}

// Secrets is the secret store (the system keychain in the app).
type Secrets interface {
	Get(ref string) (domain.Secret, error)
	Set(ref string, value domain.Secret) error
	Delete(ref string) error
}

// Service reads and changes the proxy settings.
type Service struct {
	prefs   Prefs
	secrets Secrets
	now     func() time.Time
	ref     string // where this data folder keeps its proxy password

	mu     sync.Mutex
	cached Config
	at     time.Time
}

// New returns a Service.
func New(prefs Prefs, secrets Secrets, now func() time.Time) *Service {
	return &Service{prefs: prefs, secrets: secrets, now: now, ref: PasswordRef}
}

// WithScope keeps the password under a reference of its own, so another data folder (a throwaway DBVIEW_HOME)
// cannot read, replace or delete it. scope is an id that stays the same for one data folder.
func (s *Service) WithScope(scope string) *Service {
	s.ref = PasswordRef + "/" + scope
	return s
}

// AdoptLegacyPassword copies the password the unscoped reference holds into this data folder's own reference, once.
// It is meant for a data folder that already had a proxy user before it got a scope, and it never deletes the old
// entry, which another data folder may still use.
func (s *Service) AdoptLegacyPassword(ctx context.Context) error {
	if s.ref == PasswordRef {
		return nil
	}
	user, err := s.prefs.Get(ctx, "proxy.user")
	if err != nil || user.Value == "" {
		return err
	}
	if _, err := s.secrets.Get(s.ref); err == nil {
		return nil
	}
	pw, err := s.secrets.Get(PasswordRef)
	if errs.CodeOf(err) == errs.NotFound {
		return nil
	} else if err != nil {
		return errs.Wrap(errs.SecretUnavailable, "The proxy password cannot be read from the keychain.", err)
	}
	return s.secrets.Set(s.ref, pw)
}

// View is the saved setting as it is shown: no password, only whether one is kept.
type View struct {
	Mode        Mode   `json:"mode"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Bypass      string `json:"bypass"`
	HasPassword bool   `json:"hasPassword"`
}

// Load reads the saved config. The password is read (from the keychain) only for a manual proxy with a user.
func (s *Service) Load(ctx context.Context) (Config, error) {
	var c Config
	get := func(name string) (string, error) {
		e, err := s.prefs.Get(ctx, name)
		return e.Value, err
	}
	mode, err := get("proxy.mode")
	if err != nil {
		return c, err
	}
	c.Mode = Mode(mode)
	if c.Host, err = get("proxy.host"); err != nil {
		return c, err
	}
	port, err := get("proxy.port")
	if err != nil {
		return c, err
	}
	c.Port, _ = strconv.Atoi(port)
	if c.User, err = get("proxy.user"); err != nil {
		return c, err
	}
	bypass, err := get("proxy.bypass")
	if err != nil {
		return c, err
	}
	c.Bypass = ParseBypass(bypass)
	if c.Mode == Manual && c.User != "" {
		pw, err := s.secrets.Get(s.ref)
		if err != nil && errs.CodeOf(err) != errs.NotFound {
			return c, errs.Wrap(errs.SecretUnavailable, "The proxy password cannot be read from the keychain.", err)
		}
		c.Password = pw
	}
	return c, nil
}

// Source is the config for Func and NewClient: the saved one, at most cacheFor old.
func (s *Service) Source() (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.at.IsZero() && s.now().Sub(s.at) < cacheFor {
		return s.cached, nil
	}
	c, err := s.Load(context.Background())
	if err != nil {
		return Config{}, err
	}
	s.cached, s.at = c, s.now()
	return c, nil
}

func (s *Service) forget() {
	s.mu.Lock()
	s.at = time.Time{}
	s.mu.Unlock()
}

// HasPassword says whether a proxy password is stored.
func (s *Service) HasPassword() (bool, error) {
	_, err := s.secrets.Get(s.ref)
	if errs.CodeOf(err) == errs.NotFound {
		return false, nil
	}
	return err == nil, err
}

// View returns the saved setting.
func (s *Service) View(ctx context.Context) (View, error) {
	c, err := s.Load(ctx)
	if err != nil {
		return View{}, err
	}
	has, err := s.HasPassword()
	if err != nil {
		return View{}, errs.Wrap(errs.SecretUnavailable, "The proxy password cannot be read from the keychain.", err)
	}
	return View{Mode: c.Mode, Host: c.Host, Port: c.Port, User: c.User, Bypass: strings.Join(c.Bypass, ", "), HasPassword: has}, nil
}

// Update is a change to the proxy setting. A nil field keeps its value.
type Update struct {
	Mode   *Mode
	Host   *string
	Port   *int
	User   *string
	Bypass *string
	// Password replaces the stored password; ClearPassword removes it.
	Password      *domain.Secret
	ClearPassword bool
}

// Merge returns the saved config with u applied, without saving anything. The saved password is kept unless u changes it.
func (s *Service) Merge(ctx context.Context, u Update) (Config, error) {
	switch {
	case u.Password != nil && u.ClearPassword:
		return Config{}, errs.New(errs.InvalidArgument, "Set the proxy password or clear it, not both.").WithDetail("field: password")
	case u.Password != nil && u.Password.Empty():
		return Config{}, errs.New(errs.InvalidArgument, "The proxy password is empty.").WithDetail("field: password").WithHint("Clear the password to remove it.")
	}
	c, err := s.Load(ctx)
	if err != nil {
		return Config{}, err
	}
	if u.Mode != nil {
		c.Mode = *u.Mode
	}
	if u.Host != nil {
		c.Host = strings.TrimSpace(*u.Host)
	}
	if u.Port != nil {
		c.Port = *u.Port
	}
	if u.User != nil {
		c.User = *u.User
	}
	if u.Bypass != nil {
		c.Bypass = ParseBypass(*u.Bypass)
	}
	switch {
	case u.Password != nil:
		c.Password = *u.Password
	case u.ClearPassword, c.User == "":
		c.Password = ""
	case c.Password == "":
		if c.Password, err = s.secrets.Get(s.ref); err != nil && errs.CodeOf(err) != errs.NotFound {
			return Config{}, errs.Wrap(errs.SecretUnavailable, "The proxy password cannot be read from the keychain.", err)
		}
	}
	return c, nil
}

// Update checks the whole result first, then stores it: the settings and the password are never half changed by a
// value that is wrong. The password goes to the secret store only.
func (s *Service) Update(ctx context.Context, u Update) (View, error) {
	c, err := s.Merge(ctx, u)
	if err != nil {
		return View{}, err
	}
	if err := c.Validate(); err != nil {
		return View{}, err
	}
	switch {
	case u.Password != nil:
		err = s.SetPassword(*u.Password)
	case u.ClearPassword || c.User == "":
		err = s.secrets.Delete(s.ref) // no user, no password: do not keep one nobody uses
	}
	if err != nil {
		return View{}, err
	}
	for name, v := range map[string]*string{
		"proxy.mode": ptrIf(u.Mode != nil, string(c.Mode)), "proxy.host": ptrIf(u.Host != nil, c.Host),
		"proxy.port": ptrIf(u.Port != nil, strconv.Itoa(c.Port)), "proxy.user": ptrIf(u.User != nil, c.User),
		"proxy.bypass": ptrIf(u.Bypass != nil, strings.Join(c.Bypass, ", ")),
	} {
		if v == nil {
			continue
		}
		if _, err := s.prefs.Set(ctx, name, *v); err != nil {
			return View{}, err
		}
	}
	s.forget()
	return s.View(ctx)
}

func ptrIf(ok bool, v string) *string {
	if !ok {
		return nil
	}
	return &v
}

// SetPassword stores the proxy password in the secret store.
func (s *Service) SetPassword(pw domain.Secret) error {
	if pw.Empty() {
		return errs.New(errs.InvalidArgument, "The proxy password is empty.").WithDetail("field: password").WithHint("Use ClearPassword (or `settings unset proxy.password`) to remove it.")
	}
	if err := s.secrets.Set(s.ref, pw); err != nil {
		return errs.Wrap(errs.SecretUnavailable, "The proxy password cannot be saved in the keychain.", err)
	}
	s.forget()
	return nil
}

// ClearPassword removes the stored proxy password.
func (s *Service) ClearPassword() error {
	if err := s.secrets.Delete(s.ref); err != nil {
		return errs.Wrap(errs.SecretUnavailable, "The proxy password cannot be removed from the keychain.", err)
	}
	s.forget()
	return nil
}
