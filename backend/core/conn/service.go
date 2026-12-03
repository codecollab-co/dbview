// Package conn is the connection service: saving connections, keeping their
// passwords in the secret store, testing them and opening sessions.
package conn

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// Repository stores connection records. It never sees passwords.
type Repository interface {
	List(ctx context.Context) ([]domain.Connection, error)
	// Get returns NOT_FOUND when the id is unknown.
	Get(ctx context.Context, id domain.ConnectionID) (domain.Connection, error)
	// FindByName returns NOT_FOUND when no connection has the name (case-insensitive).
	FindByName(ctx context.Context, name string) (domain.Connection, error)
	// Save inserts or updates by id. A name clash is CONFLICT.
	Save(ctx context.Context, c domain.Connection) error
	// Delete returns NOT_FOUND when the id is unknown.
	Delete(ctx context.Context, id domain.ConnectionID) error
}

// Secrets stores passwords outside the app database.
type Secrets interface {
	// Get returns NOT_FOUND when nothing is stored under ref.
	Get(ref string) (domain.Secret, error)
	Set(ref string, value domain.Secret) error
	// Delete succeeds when nothing is stored under ref.
	Delete(ref string) error
}

// Service manages connections.
type Service struct {
	repo    Repository
	secrets Secrets
	reg     *driver.Registry
	ids     domain.IDGenerator
	now     func() time.Time
	cloud   CloudAccess     // optional: tunnels and cloud tokens (tunnel.go)
	groups  GroupRepository // optional: groups and ordering (groups.go)
}

// New returns a Service.
func New(repo Repository, secrets Secrets, reg *driver.Registry, ids domain.IDGenerator, now func() time.Time) *Service {
	return &Service{repo: repo, secrets: secrets, reg: reg, ids: ids, now: now}
}

// Types lists the database types the app can connect to.
func (s *Service) Types() []driver.DatabaseType { return s.reg.Types() }

// Dialect returns the SQL dialect of the connection's database type.
func (s *Service) Dialect(c domain.Connection) (domain.Dialect, error) {
	typ, _, err := s.reg.Lookup(c.TypeID)
	return typ.Dialect, err
}

// List returns all connections ordered by name.
func (s *Service) List(ctx context.Context) ([]domain.Connection, error) {
	return s.repo.List(ctx)
}

// Get returns one connection by id.
func (s *Service) Get(ctx context.Context, id domain.ConnectionID) (domain.Connection, error) {
	return s.repo.Get(ctx, id)
}

// Resolve finds a connection by id or by name. People type names; scripts keep ids.
func (s *Service) Resolve(ctx context.Context, ref string) (domain.Connection, error) {
	if _, err := domain.ParseID("connection", ref); err == nil {
		return s.repo.Get(ctx, domain.ConnectionID(ref))
	}
	c, err := s.repo.FindByName(ctx, ref)
	if errs.CodeOf(err) == errs.NotFound {
		return domain.Connection{}, errs.Newf(errs.NotFound, "No connection is called %q.", ref).
			WithHint("Run `dbview connections list` to see the saved connections.")
	}
	return c, err
}

// SaveInput is a create (empty ID) or an update (existing ID).
type SaveInput struct {
	Connection domain.Connection
	// Password: nil keeps the stored password, a pointer to "" removes it, anything else replaces it.
	Password *domain.Secret
	// ExpectedUpdatedAt guards updates: when set and the stored record changed, Save returns CONFLICT.
	ExpectedUpdatedAt *time.Time
}

// Save creates or updates a connection and returns the stored record.
func (s *Service) Save(ctx context.Context, in SaveInput) (domain.Connection, error) {
	c := in.Connection
	c.Name = strings.TrimSpace(c.Name)
	c.Host = strings.TrimSpace(c.Host)

	typ, _, err := s.reg.Lookup(c.TypeID)
	if err != nil {
		return domain.Connection{}, err
	}
	if typ.FileBased {
		// A relative path would mean something different in every process; keep the absolute one.
		if c.Database = strings.TrimSpace(c.Database); c.Database != "" {
			abs, err := filepath.Abs(c.Database)
			if err != nil {
				return domain.Connection{}, errs.Wrap(errs.InvalidArgument, "The database path is not valid.", err).WithDetail("field: database")
			}
			c.Database = abs
		}
		c.TLS = domain.TLSDisable
	} else if c.Port == 0 {
		c.Port = typ.DefaultPort
	}
	if err := checkOptions(typ, c.Options); err != nil {
		return domain.Connection{}, err
	}
	if c.Environment == "" {
		c.Environment = "dev"
	}
	if c.Mode == "" {
		c.Mode = domain.ModeReadOnly // the safe default
	}
	if c.TLS == "" {
		c.TLS = domain.TLSPrefer
	}

	now := s.now().UTC()
	isNew := c.ID == ""
	if isNew {
		c.ID = domain.ConnectionID(s.ids.New())
		c.CreatedAt = now
	} else {
		existing, err := s.repo.Get(ctx, c.ID)
		if err != nil {
			return domain.Connection{}, err
		}
		if in.ExpectedUpdatedAt != nil && !existing.UpdatedAt.Equal(*in.ExpectedUpdatedAt) {
			return domain.Connection{}, errs.New(errs.Conflict, "The connection was changed since you loaded it.").
				WithHint("Reload it and apply your change again.")
		}
		c.CreatedAt = existing.CreatedAt
		c.SecretRef = existing.SecretRef
		if in.Password == nil {
			if err := CheckSecretTarget(existing, c); err != nil {
				return domain.Connection{}, err
			}
		}
	}
	c.UpdatedAt = now

	if err := c.Validate(typ.FileBased); err != nil {
		return domain.Connection{}, err
	}
	if other, err := s.repo.FindByName(ctx, c.Name); err == nil && other.ID != c.ID {
		return domain.Connection{}, errs.Newf(errs.Conflict, "A connection called %q already exists.", c.Name)
	} else if err != nil && errs.CodeOf(err) != errs.NotFound {
		return domain.Connection{}, err
	}

	// The password is written before the record so a failed write never leaves a
	// record that points at a missing secret. A failed insert removes it again.
	var oldRef string
	if in.Password != nil {
		oldRef = c.SecretRef
		if in.Password.Empty() {
			c.SecretRef = ""
		} else {
			c.SecretRef = "connection/" + string(c.ID)
			if err := s.secrets.Set(c.SecretRef, *in.Password); err != nil {
				return domain.Connection{}, secretError("save the password", err)
			}
		}
	}
	var prev domain.Connection
	if !isNew {
		prev, _ = s.repo.Get(ctx, c.ID) // read again: c.SecretRef and the options may differ from the stored record
	}
	if err := s.repo.Save(ctx, c); err != nil {
		if in.Password != nil && isNew && c.SecretRef != "" {
			err = errors.Join(err, s.secrets.Delete(c.SecretRef))
		}
		return domain.Connection{}, err
	}
	if !isNew && TunnelTargetChanged(prev, c) {
		// Same rule as the password: a saved SSH secret is never carried to another tunnel target.
		if err := s.deleteTunnelSecret(c.ID); err != nil {
			return c, err
		}
	}
	if in.Password != nil && in.Password.Empty() && oldRef != "" {
		if err := s.secrets.Delete(oldRef); err != nil {
			return c, secretError("remove the old password", err)
		}
	}
	return c, nil
}

// SessionsStale reports whether sessions opened for old must not outlive the change to c: the access mode, the
// target (host, port, user, database, TLS, options such as the tunnel) or the password decide what a session may do
// and whom it talks to. A change of name, colour or environment label leaves sessions alone.
func SessionsStale(old, c domain.Connection, passwordSet bool) bool {
	return passwordSet || old.Mode != c.Mode || old.Host != c.Host || old.Port != c.Port || old.User != c.User ||
		old.Database != c.Database || old.TLS != c.TLS || !maps.Equal(old.Options, c.Options)
}

// checkOptions refuses driver properties that are not on the type's allow-list. The core's own keys ("tunnel.",
// "credential.") are checked where they are used.
func checkOptions(typ driver.DatabaseType, opts map[string]string) error {
	if typ.OptionKeys == nil {
		return nil // the driver of this type reads no options (only the JDBC bridge does), so there is nothing to allow
	}
	for k := range opts {
		if strings.HasPrefix(k, tunnelPrefix) || strings.HasPrefix(k, credentialPrefix) || typ.AllowsOption(k) {
			continue
		}
		return errs.Newf(errs.InvalidArgument, "The option %q is not a setting that %s connections accept.", k, typ.Name).
			WithDetail("field: options").
			WithHint("Allowed driver options: " + allowedList(typ) + ". TLS and certificate settings have their own fields.")
	}
	return nil
}

func allowedList(typ driver.DatabaseType) string {
	if len(typ.OptionKeys) == 0 {
		return "none"
	}
	return strings.Join(typ.OptionKeys, ", ")
}

// CheckSecretTarget refuses to keep stored's password for c when c points at another server, port, account or
// database: whoever can change those fields (a script, an agent with a shell, an imported file) could otherwise send
// the password to a server of their choice. The caller must supply the password again.
func CheckSecretTarget(stored, c domain.Connection) error {
	if stored.SecretRef == "" {
		return nil
	}
	if strings.TrimSpace(c.Host) == stored.Host && c.Port == stored.Port && c.User == stored.User && c.Database == stored.Database {
		return nil
	}
	return errs.New(errs.InvalidArgument, "The host, port, user or database changed, so the saved password is not used for the new target.").
		WithDetail("field: password").
		WithHint("Enter the password again, or change it back. A saved password is never carried to a different server.")
}

// TunnelTargetChanged reports whether any tunnel setting (host, port, user, key file, kind) differs.
func TunnelTargetChanged(stored, c domain.Connection) bool {
	return !maps.Equal(settingsWith(stored.Options, tunnelPrefix), settingsWith(c.Options, tunnelPrefix))
}

// CheckTunnelTarget is CheckSecretTarget for the SSH secret: when the tunnel settings changed and a tunnel
// secret is stored, the stored one must not be used for the new target, so the caller has to type it again.
func (s *Service) CheckTunnelTarget(stored, c domain.Connection) error {
	if !TunnelTargetChanged(stored, c) {
		return nil
	}
	if _, err := s.secrets.Get(tunnelSecretRef(stored.ID)); errs.CodeOf(err) == errs.NotFound {
		return nil // nothing stored, nothing that could be sent to another server
	}
	return errs.New(errs.InvalidArgument, "The tunnel settings changed, so the saved tunnel password is not used for the new target.").
		WithDetail("field: tunnelSecret").
		WithHint("Enter the tunnel password again, or change the tunnel back.")
}

// Duplicate copies a saved connection under a new name, with its password and its tunnel secret, and places it
// in the same group. An empty name becomes "Copy of <name>" (numbered when taken).
func (s *Service) Duplicate(ctx context.Context, id domain.ConnectionID, name string) (domain.Connection, error) {
	src, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.Connection{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Copy of " + src.Name
		for n := 2; ; n++ {
			if _, err := s.repo.FindByName(ctx, name); errs.CodeOf(err) == errs.NotFound {
				break
			} else if err != nil {
				return domain.Connection{}, err
			}
			name = "Copy of " + src.Name + " (" + strconv.Itoa(n) + ")"
		}
	}
	var pw *domain.Secret
	if src.SecretRef != "" {
		v, err := s.secrets.Get(src.SecretRef)
		if err != nil {
			return domain.Connection{}, secretError("read the password to copy", err)
		}
		pw = &v
	}
	var tunnel domain.Secret
	if v, err := s.secrets.Get(tunnelSecretRef(src.ID)); err == nil {
		tunnel = v
	} else if errs.CodeOf(err) != errs.NotFound {
		return domain.Connection{}, secretError("read the tunnel password to copy", err)
	}
	cp := src
	cp.ID, cp.Name, cp.SecretRef = "", name, ""
	out, err := s.Save(ctx, SaveInput{Connection: cp, Password: pw})
	if err != nil {
		return domain.Connection{}, err
	}
	fail := func(err error) (domain.Connection, error) {
		return domain.Connection{}, errors.Join(err, s.Delete(ctx, out.ID))
	}
	if !tunnel.Empty() {
		if err := s.SetTunnelSecret(ctx, out.ID, tunnel); err != nil {
			return fail(err)
		}
	}
	if src.GroupID != "" && s.groups != nil {
		if err := s.groups.MoveConnections(ctx, []domain.ConnectionID{out.ID}, src.GroupID, ""); err != nil {
			return fail(err)
		}
	}
	if again, err := s.repo.Get(ctx, out.ID); err == nil {
		out = again // the group and position are filled on read
	}
	return out, nil
}

// Delete removes a connection and its saved password.
func (s *Service) Delete(ctx context.Context, id domain.ConnectionID) error {
	c, err := s.repo.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := s.repo.Delete(ctx, id); err != nil {
		return err
	}
	if c.SecretRef != "" {
		if err := s.secrets.Delete(c.SecretRef); err != nil {
			return secretError("remove the password of the deleted connection", err)
		}
	}
	return s.deleteTunnelSecret(id)
}

// openTimeout bounds how long connecting may take.
const openTimeout = 15 * time.Second

// OpenOption changes how Open builds the session.
type OpenOption func(*openOptions)

type openOptions struct{ readOnly bool }

// ReadOnly opens a read-only session even when the connection's mode would allow writes.
// Agent callers get it for everything except an approved write (the Guard is only the first layer).
func ReadOnly() OpenOption { return func(o *openOptions) { o.readOnly = true } }

// Open opens a session for c. A non-empty database overrides the saved one,
// which is how the explorer looks into other databases on the same server (a
// file-based database has no other databases, so the override is refused); a
// non-empty schema becomes the default for unqualified names. The session is
// read-only when the connection is, or when ReadOnly is passed. The caller closes
// the session.
func (s *Service) Open(ctx context.Context, c domain.Connection, database, schema string, opts ...OpenOption) (driver.Session, error) {
	typ, drv, err := s.reg.Lookup(c.TypeID)
	if err != nil {
		return nil, err
	}
	if typ.FileBased && database != "" && database != c.Database {
		// Any other value would be a file path chosen by the caller, not by the person who saved the connection.
		return nil, errs.New(errs.InvalidArgument, "This database type has no other databases to switch to.").
			WithDetail("field: database").WithHint("Leave the database empty; open another file by saving a connection for it.")
	}
	var o openOptions
	for _, opt := range opts {
		opt(&o)
	}
	var secret domain.Secret
	if c.SecretRef != "" {
		if secret, err = s.secrets.Get(c.SecretRef); err != nil {
			return nil, secretError("read the saved password", err)
		}
	}
	if database == "" {
		database = c.Database
	}
	cfg, release, err := s.applyAccess(ctx, c, driver.OpenConfig{
		Host: c.Host, Port: c.Port, User: c.User, Secret: secret, Database: database, Schema: schema,
		Options: c.Options, TLS: c.TLS, ReadOnly: o.readOnly || c.Mode == domain.ModeReadOnly,
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	sess, err := drv.Open(ctx, cfg)
	return attach(sess, err, release)
}

// TestStep is one stage of a connection test.
type TestStep struct {
	Name       string `json:"name"`
	OK         bool   `json:"ok"`
	DurationMs int64  `json:"durationMs"`
	Message    string `json:"message,omitempty"`
}

// TestReport is the result of Test. A failed test is a report with OK false and
// Failure set, not an error from Test itself.
type TestReport struct {
	OK      bool               `json:"ok"`
	Steps   []TestStep         `json:"steps"`
	Server  *driver.ServerInfo `json:"server,omitempty"`
	Failure *errs.Error        `json:"-"`
}

// Test connects with the saved settings and reports each step.
func (s *Service) Test(ctx context.Context, c domain.Connection) TestReport {
	var rep TestReport
	step := func(name string, fn func() (string, error)) bool {
		start := s.now()
		msg, err := fn()
		st := TestStep{Name: name, OK: err == nil, DurationMs: s.now().Sub(start).Milliseconds(), Message: msg}
		if err != nil {
			rep.Failure = errs.From(err)
			st.Message = rep.Failure.Message
		}
		rep.Steps = append(rep.Steps, st)
		return err == nil
	}

	ctx = withReporter(ctx, func(st TestStep) { rep.Steps = append(rep.Steps, st) }) // tunnel stages
	var sess driver.Session
	if !step("connect", func() (string, error) {
		var err error
		sess, err = s.Open(ctx, c, "", "")
		return "", err
	}) {
		return rep
	}
	defer func() { _ = sess.Close() }()

	if !step("ping", func() (string, error) { return "", sess.Ping(ctx) }) {
		return rep
	}
	if !step("server version", func() (string, error) {
		info, err := sess.ServerInfo(ctx)
		if err == nil {
			rep.Server = &info
			return info.Product + " " + info.Version, nil
		}
		return "", err
	}) {
		return rep
	}
	rep.OK = true
	return rep
}

func secretError(doing string, err error) error {
	return errs.Wrap(errs.SecretUnavailable, "Could not "+doing+".", err).
		WithHint("Check that the system keychain is unlocked and DBView may use it.")
}
