// Package settings holds the user's preferences: a small set of named, typed
// values stored in the app database. Only keys listed in Keys can be set, so a
// typo is an error instead of a value nobody reads.
package settings

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/codecollab-co/dbview/core/errs"
)

// Repository stores raw values. Values are JSON text.
type Repository interface {
	// Get returns NOT_FOUND when the key has no stored value.
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, valueJSON string, at time.Time) error
	// Delete succeeds when the key has no stored value.
	Delete(ctx context.Context, key string) error
}

// Kind is the type of a setting's value.
type Kind string

// The value kinds.
const (
	Int      Kind = "int"
	Duration Kind = "duration"
	Bool     Kind = "bool"     // true or false
	Float    Kind = "float"    // FMin to FMax
	Enum     Kind = "enum"     // one of Choices
	Text     Kind = "text"     // short free text (TextRule says what is allowed)
	Shortcut Kind = "shortcut" // a key binding such as Mod+Shift+K, or empty for none
)

// Key describes one setting.
type Key struct {
	Name         string         `json:"key"`
	Kind         Kind           `json:"kind"`
	Default      string         `json:"default"`
	Min, Max     int            `json:"-"` // Int only; Max 0 means no upper limit
	FMin, FMax   float64        `json:"-"` // Float only
	Choices      []string       `json:"choices,omitempty"`
	Group        string         `json:"group,omitempty"` // editor options: "editor"; shortcuts: the scope (global, workspace, editor, results)
	Title        string         `json:"title,omitempty"`
	Description  string         `json:"description"`
	AllowedChars *regexp.Regexp `json:"-"` // Text only: the whole value must match
	MaxLen       int            `json:"-"` // Text only: longest value in bytes; 0 means 200
}

// Keys is every setting that is listed by default. The CLI uses the query.* keys as the defaults of its flags.
// Shortcut keys ("shortcut.<id>", see Shortcuts) are not listed here; Get, Set and Unset accept them too.
var Keys = slices.Concat(queryKeys, proxyKeys, editorKeys)

var queryKeys = []Key{
	{Name: "query.limit", Kind: Int, Default: "1000", Min: 1, Max: 100_000, Description: "Rows kept per statement when a result is streamed."},
	{Name: "query.pageSize", Kind: Int, Default: "200", Min: 1, Max: 10_000, Description: "Rows per page in paged mode."},
	{Name: "query.timeout", Kind: Duration, Default: "0s", Description: "Stop a statement after this long, for example 30s. 0s means no limit."},
	{Name: "txn.idleTimeout", Kind: Duration, Default: "15m0s", Description: "Roll back a manual transaction that has run no statement for this long, for example 10m. 0s means never."},
}

// Entry is a setting with its current value.
type Entry struct {
	Key
	Value  string `json:"value"`
	Source string `json:"source"` // "default" or "stored"
}

// Service reads and writes settings.
type Service struct {
	repo Repository
	now  func() time.Time
}

// New returns a Service.
func New(repo Repository, now func() time.Time) *Service { return &Service{repo: repo, now: now} }

func find(name string) (Key, error) {
	for _, k := range Keys {
		if k.Name == name {
			return k, nil
		}
	}
	if k, ok := shortcutKey(name); ok {
		return k, nil
	}
	names := make([]string, len(Keys))
	for i, k := range Keys {
		names[i] = k.Name
	}
	sort.Strings(names)
	return Key{}, errs.Newf(errs.InvalidArgument, "There is no setting called %q.", name).
		WithHint("The settings are: " + strings.Join(names, ", ") + ", and shortcut.<id> for each keyboard shortcut (see `dbview settings get shortcut.editor.run`).")
}

// normalize checks raw against the key's kind and returns the canonical text.
func normalize(k Key, raw string) (string, error) {
	bad := func(msg string) error {
		return errs.New(errs.InvalidArgument, msg).WithDetail("field: " + k.Name)
	}
	raw = strings.TrimSpace(raw)
	switch k.Kind {
	case Int:
		n, err := strconv.Atoi(raw)
		if err != nil || n < k.Min || (k.Max > 0 && n > k.Max) {
			return "", bad(k.Name + " must be a whole number between " + strconv.Itoa(k.Min) + " and " + strconv.Itoa(k.Max) + ".")
		}
		return strconv.Itoa(n), nil
	case Duration:
		d, err := time.ParseDuration(raw)
		if err != nil || d < 0 {
			return "", bad(k.Name + " must be a duration such as 30s or 2m, not negative.")
		}
		return d.String(), nil
	case Bool:
		if raw != "true" && raw != "false" {
			return "", bad(k.Name + " must be true or false.")
		}
		return raw, nil
	case Float:
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(f) || f < k.FMin || f > k.FMax {
			return "", bad(k.Name + " must be a number between " + trimFloat(k.FMin) + " and " + trimFloat(k.FMax) + ".")
		}
		return trimFloat(f), nil
	case Enum:
		if !slices.Contains(k.Choices, raw) {
			return "", bad(k.Name + " must be one of: " + strings.Join(k.Choices, ", ") + ".")
		}
		return raw, nil
	case Text:
		if len(raw) > cmp.Or(k.MaxLen, 200) || strings.IndexFunc(raw, unicode.IsControl) >= 0 || (k.AllowedChars != nil && !k.AllowedChars.MatchString(raw)) {
			return "", bad(k.Name + " is too long or has characters that are not allowed here.")
		}
		return raw, nil
	case Shortcut:
		if raw == "" {
			return "", nil // unassigned
		}
		b, err := CanonicalBinding(raw)
		if err != nil {
			return "", bad(err.Error())
		}
		return b, nil
	}
	return "", bad("unknown kind")
}

func trimFloat(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// Get returns one setting.
func (s *Service) Get(ctx context.Context, name string) (Entry, error) {
	k, err := find(name)
	if err != nil {
		return Entry{}, err
	}
	e := Entry{Key: k, Value: k.Default, Source: "default"}
	raw, err := s.repo.Get(ctx, name)
	switch {
	case errs.CodeOf(err) == errs.NotFound:
		return e, nil
	case err != nil:
		return Entry{}, err
	}
	var v string
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return Entry{}, errs.Wrap(errs.Internal, "The stored value of "+name+" is damaged.", err).
			WithHint("Run `dbview settings unset " + name + "` to go back to the default.")
	}
	e.Value, e.Source = v, "stored"
	return e, nil
}

// List returns every setting, with defaults for the ones never set.
func (s *Service) List(ctx context.Context) ([]Entry, error) {
	out := make([]Entry, 0, len(Keys))
	for _, k := range Keys {
		e, err := s.Get(ctx, k.Name)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// Set validates and stores a value, written as text (values are stored as JSON strings
// so every adapter reads them the same way).
func (s *Service) Set(ctx context.Context, name, raw string) (Entry, error) {
	k, err := find(name)
	if err != nil {
		return Entry{}, err
	}
	v, err := normalize(k, raw)
	if err != nil {
		return Entry{}, err
	}
	if k.Kind == Shortcut && v != "" {
		if other, err := s.shortcutOwner(ctx, k, v); err != nil {
			return Entry{}, err
		} else if other != "" {
			return Entry{}, errs.Newf(errs.Conflict, "%s is already used by %q.", v, other).
				WithDetail("field: " + k.Name).WithHint("Clear or change that shortcut first, or use the app's Settings, which can take it over.")
		}
	}
	b, _ := json.Marshal(v)
	if err := s.repo.Set(ctx, name, string(b), s.now().UTC()); err != nil {
		return Entry{}, err
	}
	return s.Get(ctx, name)
}

// Unset removes the stored value so the default applies again.
func (s *Service) Unset(ctx context.Context, name string) (Entry, error) {
	if _, err := find(name); err != nil {
		return Entry{}, err
	}
	if err := s.repo.Delete(ctx, name); err != nil {
		return Entry{}, err
	}
	return s.Get(ctx, name)
}

// Int returns the value of an Int setting.
func (s *Service) Int(ctx context.Context, name string) (int, error) {
	e, err := s.Get(ctx, name)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(e.Value)
}

// Duration returns the value of a Duration setting.
func (s *Service) Duration(ctx context.Context, name string) (time.Duration, error) {
	e, err := s.Get(ctx, name)
	if err != nil {
		return 0, err
	}
	return time.ParseDuration(e.Value)
}
