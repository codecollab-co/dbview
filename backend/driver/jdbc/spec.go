package jdbc

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// Spec describes one database type reached through a JDBC driver. It is data:
// adding a database is adding a Spec, with no new code unless its errors or
// paging differ.
type Spec struct {
	Type driver.DatabaseType
	// DriverID names the folder under the drivers directory that holds the jars.
	DriverID string
	// Source is where the driver can be downloaded from; nil when the vendor requires a login.
	Source *Source
	// URL is the JDBC URL template. {host}, {port} and {database} are checked against a strict
	// character set before they are put in, so a field can never add URL parameters.
	URL string
	// Props are JDBC properties; the same placeholders apply, plus {schema}. Placeholders whose
	// value is empty drop the property. Options listed in Type.OptionKeys override these; the TLS properties win over both.
	Props map[string]string
	// TLSURL replaces URL for a TLS mode (Oracle uses another protocol for TLS).
	TLSURL map[domain.TLSMode]string
	// TLS adds properties for a TLS mode; a missing mode adds nothing.
	TLS map[domain.TLSMode]map[string]string
	// NativeReadOnly is true when the JDBC driver itself refuses writes on a read-only connection.
	// When false, the driver checks every statement of a read-only session with the Guard rules
	// of Type.Dialect as a second layer.
	NativeReadOnly bool
	// Page wraps a SELECT to return one page; {sql}, {limit} and {offset} are replaced. Empty means no paging.
	Page string
	// Errors maps vendor error codes to error codes, before the generic SQLState rules.
	Errors map[int]errs.Code
	// SystemSchemas are schemas to flag as built in, besides the common ones.
	SystemSchemas []string
	// CancelOnClose cancels a statement before closing it when rows are unread. SQL Server needs it:
	// without it, closing waits for the server to send the rest of the result.
	CancelOnClose bool
	// StripSemicolon removes one trailing semicolon, which Oracle's driver rejects (ORA-00911).
	StripSemicolon bool
	// NoCatalogs is true for databases whose JDBC driver reports no catalogs (Oracle); the
	// session then lists its own database name.
	NoCatalogs bool
}

var (
	hostRe = regexp.MustCompile(`^[A-Za-z0-9._:\-\[\]]{1,253}$`)
	nameRe = regexp.MustCompile(`^[A-Za-z0-9._$#\-]{0,128}$`)
)

// target is a ready-to-use JDBC URL and property set.
type target struct {
	url   string
	props map[string]string
}

// build fills the templates from cfg. Only the URL needs validation; properties are not parsed.
func (s Spec) build(cfg driver.OpenConfig, schema string) (target, error) {
	if strings.Contains(s.URL, "{host}") && !hostRe.MatchString(cfg.Host) {
		return target{}, errs.New(errs.InvalidArgument, "The host name has characters that cannot go in a JDBC URL.").WithDetail("field: host")
	}
	if strings.Contains(s.URL, "{database}") && !nameRe.MatchString(cfg.Database) {
		return target{}, errs.New(errs.InvalidArgument, "The database name has characters that cannot go in a JDBC URL.").WithDetail("field: database")
	}
	port := cfg.Port
	if port == 0 {
		port = s.Type.DefaultPort
	}
	tpl := s.URL
	if u := s.TLSURL[cfg.TLS]; u != "" {
		tpl = u
	}
	fill := strings.NewReplacer("{host}", cfg.Host, "{port}", strconv.Itoa(port), "{database}", cfg.Database, "{schema}", schema)
	t := target{url: fill.Replace(tpl), props: map[string]string{}}
	add := func(m map[string]string) {
		for k, v := range m {
			if v = fill.Replace(v); v != "" {
				t.props[k] = v
			}
		}
	}
	add(s.Props)
	for k, v := range cfg.Options {
		if s.Type.AllowsOption(k) { // a saved connection may hold keys from before the allow-list: they are dropped
			t.props[k] = v
		}
	}
	add(s.TLS[cfg.TLS]) // last: nothing a connection sets can weaken the TLS mode it chose
	return t, nil
}

// wrapPage fills the page template.
func (s Spec) wrapPage(sql string, limit, offset int) string {
	return strings.NewReplacer("{sql}", strings.TrimRight(sql, "; \t\r\n"), "{limit}", strconv.Itoa(limit), "{offset}", strconv.Itoa(offset)).Replace(s.Page)
}

func (s Spec) validate() error {
	if s.DriverID == "" || s.URL == "" || !s.Type.Dialect.Valid() {
		return fmt.Errorf("jdbc: incomplete spec for %q", s.Type.ID)
	}
	return nil
}
