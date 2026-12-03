package conn

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// ExportFormat names the connection file format; ExportVersion is bumped only for a breaking change.
const (
	ExportFormat  = "dbview-connections"
	ExportVersion = 1
)

// ExportedConnection is a connection as it travels in a file. It carries no id
// and no password: the importing side makes new ids and asks for passwords again.
type ExportedConnection struct {
	Name        string            `json:"name"`
	TypeID      string            `json:"type"`
	Color       string            `json:"color,omitempty"`
	Environment string            `json:"environment"`
	Mode        domain.AccessMode `json:"mode"`
	Host        string            `json:"host,omitempty"`
	Port        int               `json:"port,omitempty"`
	Database    string            `json:"database,omitempty"`
	User        string            `json:"user,omitempty"`
	Options     map[string]string `json:"options,omitempty"`
	TLS         domain.TLSMode    `json:"tls"`
}

// ExportFile is the whole file.
type ExportFile struct {
	Format      string               `json:"format"`
	Version     int                  `json:"version"`
	Connections []ExportedConnection `json:"connections"`
}

// Export returns the named connections (all when refs is empty) without passwords.
func (s *Service) Export(ctx context.Context, refs []string) (ExportFile, error) {
	var list []domain.Connection
	if len(refs) == 0 {
		var err error
		if list, err = s.repo.List(ctx); err != nil {
			return ExportFile{}, err
		}
	}
	for _, r := range refs {
		c, err := s.Resolve(ctx, r)
		if err != nil {
			return ExportFile{}, err
		}
		list = append(list, c)
	}
	f := ExportFile{Format: ExportFormat, Version: ExportVersion, Connections: make([]ExportedConnection, len(list))}
	for i, c := range list {
		f.Connections[i] = ExportedConnection{
			Name: c.Name, TypeID: c.TypeID, Color: c.Color, Environment: c.Environment, Mode: c.Mode,
			Host: c.Host, Port: c.Port, Database: c.Database, User: c.User, Options: c.Options, TLS: c.TLS,
		}
	}
	return f, nil
}

// MaxImportFile is the largest connection file ParseExport reads.
const MaxImportFile = 4 << 20

// ParseExport reads and checks a connection file. It is the trust boundary for imports.
func ParseExport(data []byte) (ExportFile, error) {
	bad := func(msg string, cause error) error {
		e := errs.New(errs.InvalidArgument, msg).WithHint("Use a file written by `dbview connections export`.")
		if cause != nil {
			e = errs.Wrap(errs.InvalidArgument, msg, cause).WithHint(e.Hint)
		}
		return e
	}
	if len(data) > MaxImportFile {
		return ExportFile{}, bad("The connection file is too large.", nil)
	}
	var f ExportFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields() // a field this version does not know could be a setting it would silently drop
	if err := dec.Decode(&f); err != nil {
		return ExportFile{}, bad("The connection file is not valid.", err)
	}
	if dec.More() {
		return ExportFile{}, bad("The connection file has text after the JSON document.", nil)
	}
	if f.Format != ExportFormat {
		return ExportFile{}, bad("This is not a DBView connection file.", nil)
	}
	if f.Version != ExportVersion {
		return ExportFile{}, errs.Newf(errs.NotSupported, "The connection file has version %d; this DBView reads version %d.", f.Version, ExportVersion)
	}
	return f, nil
}

// OnConflict says what Import does with a name that is already taken.
type OnConflict string

// The conflict choices.
const (
	ConflictSkip    OnConflict = "skip"    // leave the existing connection alone
	ConflictRename  OnConflict = "rename"  // import under "name (2)", "name (3)", ...
	ConflictReplace OnConflict = "replace" // update the existing connection; its password stays, unless the host, port, user or database differ (then it is refused)
)

// ImportOptions control Import.
type ImportOptions struct {
	OnConflict OnConflict
	// DryRun reports what would happen and changes nothing.
	DryRun bool
}

// ImportItem is what happened to one connection of the file.
type ImportItem struct {
	Name   string `json:"name"`
	Action string `json:"action"` // created, renamed, replaced, skipped or invalid
	As     string `json:"as,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Writes is true when the imported connection can run statements that change data.
	Writes bool `json:"writes,omitempty"`
}

// ImportReport lists one item per connection in the file, in file order.
type ImportReport struct {
	Items  []ImportItem `json:"items"`
	DryRun bool         `json:"dryRun,omitempty"`
}

// Import adds the connections of a file. Imported connections never have a
// password. An invalid entry is reported and skipped; the rest are still imported.
func (s *Service) Import(ctx context.Context, f ExportFile, opt ImportOptions) (ImportReport, error) {
	switch opt.OnConflict {
	case "":
		opt.OnConflict = ConflictSkip
	case ConflictSkip, ConflictRename, ConflictReplace:
	default:
		return ImportReport{}, errs.Newf(errs.InvalidArgument, "Unknown conflict choice %q.", opt.OnConflict).WithHint("Use skip, rename or replace.")
	}
	rep := ImportReport{Items: make([]ImportItem, 0, len(f.Connections)), DryRun: opt.DryRun}
	taken := map[string]bool{} // names used so far in this import, for a dry run that saves nothing
	for _, e := range f.Connections {
		item := ImportItem{Name: e.Name, Writes: e.Mode != domain.ModeReadOnly}
		c := domain.Connection{
			Name: e.Name, TypeID: e.TypeID, Color: e.Color, Environment: e.Environment, Mode: e.Mode, Host: e.Host,
			Port: e.Port, Database: e.Database, User: e.User, Options: e.Options, TLS: e.TLS,
		}
		existing, err := s.repo.FindByName(ctx, e.Name)
		found := err == nil || taken[strings.ToLower(e.Name)]
		if err != nil && errs.CodeOf(err) != errs.NotFound {
			return rep, err
		}
		in := SaveInput{Connection: c}
		switch {
		case found && opt.OnConflict == ConflictSkip:
			item.Action, item.Reason = "skipped", "A connection with this name already exists."
			rep.Items = append(rep.Items, item)
			continue
		case found && opt.OnConflict == ConflictRename:
			name, err := s.freeName(ctx, e.Name, taken)
			if err != nil {
				return rep, err
			}
			in.Connection.Name, item.Action, item.As = name, "renamed", name
		case found:
			item.Action = "replaced"
			in.Connection.ID = existing.ID
		default:
			item.Action = "created"
		}
		if opt.DryRun {
			typ, _, err := s.reg.Lookup(in.Connection.TypeID)
			if err == nil {
				err = validateDraft(&in.Connection, typ)
			}
			if err == nil && found && opt.OnConflict == ConflictReplace {
				err = CheckSecretTarget(existing, in.Connection) // the saved password stays, so it must stay with the same target
			}
			if err != nil {
				item.Action, item.Reason = "invalid", errs.From(err).Message
			}
		} else if _, err := s.Save(ctx, in); err != nil {
			if errs.CodeOf(err) == errs.InvalidArgument {
				item.Action, item.Reason = "invalid", errs.From(err).Message
				rep.Items = append(rep.Items, item)
				continue
			}
			return rep, err
		}
		taken[strings.ToLower(in.Connection.Name)] = true
		rep.Items = append(rep.Items, item)
	}
	return rep, nil
}

func (s *Service) freeName(ctx context.Context, base string, taken map[string]bool) (string, error) {
	for n := 2; ; n++ {
		name := base + " (" + strconv.Itoa(n) + ")"
		if taken[strings.ToLower(name)] {
			continue
		}
		if _, err := s.repo.FindByName(ctx, name); errs.CodeOf(err) == errs.NotFound {
			return name, nil
		} else if err != nil {
			return "", err
		}
	}
}

// validateDraft fills the defaults Save would and validates, without storing anything.
func validateDraft(c *domain.Connection, typ driver.DatabaseType) error {
	fileBased, defaultPort := typ.FileBased, typ.DefaultPort
	c.Name, c.Host = strings.TrimSpace(c.Name), strings.TrimSpace(c.Host)
	if err := checkOptions(typ, c.Options); err != nil {
		return err
	}
	if fileBased {
		if c.Database = strings.TrimSpace(c.Database); c.Database != "" {
			abs, err := filepath.Abs(c.Database)
			if err != nil {
				return errs.Wrap(errs.InvalidArgument, "The database path is not valid.", err).WithDetail("field: database")
			}
			c.Database = abs
		}
		c.TLS = domain.TLSDisable
	} else if c.Port == 0 {
		c.Port = defaultPort
	}
	if c.Environment == "" {
		c.Environment = "dev"
	}
	if c.Mode == "" {
		c.Mode = domain.ModeReadOnly
	}
	if c.TLS == "" {
		c.TLS = domain.TLSPrefer
	}
	return c.Validate(fileBased)
}

// draftSecrets serves one password for one test and stores nothing.
type draftSecrets struct{ pw domain.Secret }

const draftRef = "draft"

func (d draftSecrets) Get(ref string) (domain.Secret, error) {
	if ref != draftRef {
		return "", errs.New(errs.NotFound, "No secret is stored under that reference.") // the tunnel secret is not the database password
	}
	return d.pw, nil
}
func (draftSecrets) Set(string, domain.Secret) error { return nil }
func (draftSecrets) Delete(string) error             { return nil }

// TestDraft tests a connection that is not saved. The password is used for this
// one test only and is never stored.
func (s *Service) TestDraft(ctx context.Context, c domain.Connection, password domain.Secret) (TestReport, error) {
	typ, _, err := s.reg.Lookup(c.TypeID)
	if err != nil {
		return TestReport{}, err
	}
	if err := validateDraft(&c, typ); err != nil {
		return TestReport{}, err
	}
	c.SecretRef = ""
	if !password.Empty() {
		c.SecretRef = draftRef
	}
	tmp := *s // same driver registry and tunnel hooks; only the secret store differs
	tmp.secrets = draftSecrets{pw: password}
	return tmp.Test(ctx, c), nil
}

// Prepare fills in the defaults Save would and checks the connection, including
// that its name is free, without storing anything. It backs dry runs.
func (s *Service) Prepare(ctx context.Context, c domain.Connection) (domain.Connection, error) {
	typ, _, err := s.reg.Lookup(c.TypeID)
	if err != nil {
		return domain.Connection{}, err
	}
	if err := validateDraft(&c, typ); err != nil {
		return domain.Connection{}, err
	}
	if other, err := s.repo.FindByName(ctx, c.Name); err == nil && other.ID != c.ID {
		return domain.Connection{}, errs.Newf(errs.Conflict, "A connection called %q already exists.", c.Name)
	} else if err != nil && errs.CodeOf(err) != errs.NotFound {
		return domain.Connection{}, err
	}
	return c, nil
}
