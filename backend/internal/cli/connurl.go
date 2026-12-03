package cli

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/errs"
)

// urlParts are the fields a connection URL can carry. Empty means "not in the URL".
type urlParts struct {
	TypeID, Host, Database, User, TLS string
	Port                              int
}

// parseConnURL reads postgres://user@host:5432/db?sslmode=require and the same shapes for
// mysql, mariadb and sqlite (sqlite:///abs/path.db). A password in the URL is refused: it would
// end up in the shell history and the process list.
func parseConnURL(raw string) (urlParts, error) {
	bad := func(msg string) error {
		return errs.New(errs.InvalidArgument, msg).WithDetail("field: url").
			WithHint("Use postgres://user@host:5432/database, mysql://..., mariadb://... or sqlite:///path/to/file.db.")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return urlParts{}, bad("The connection URL is not valid.")
	}
	var p urlParts
	switch strings.ToLower(u.Scheme) {
	case "postgres", "postgresql":
		p.TypeID = "postgres"
	case "mysql":
		p.TypeID = "mysql"
	case "mariadb":
		p.TypeID = "mariadb"
	case "sqlite", "file":
		p.TypeID = "sqlite"
	default:
		return urlParts{}, bad("The URL scheme " + u.Scheme + " is not supported.")
	}
	if _, has := u.User.Password(); has {
		return urlParts{}, errs.New(errs.InvalidArgument, "The URL contains a password.").WithDetail("field: url").
			WithHint("Remove it from the URL and pipe the password with --password-stdin.")
	}
	if p.TypeID == "sqlite" {
		p.Database = u.Path
		if p.Database == "" {
			p.Database = u.Opaque
		}
		if p.Database == "" || u.Host != "" || u.RawQuery != "" {
			return urlParts{}, bad("A SQLite URL looks like sqlite:///absolute/path.db.")
		}
		return p, nil
	}
	p.Host = u.Hostname()
	if ps := u.Port(); ps != "" {
		if p.Port, err = strconv.Atoi(ps); err != nil {
			return urlParts{}, bad("The port in the URL is not a number.")
		}
	}
	p.Database, p.User = strings.TrimPrefix(u.Path, "/"), u.User.Username()
	for key, vals := range u.Query() {
		switch strings.ToLower(key) {
		case "sslmode", "ssl-mode", "tls":
			if p.TLS = tlsFromURL(vals[0]); p.TLS == "" {
				return urlParts{}, bad("The TLS option " + vals[0] + " is not supported.")
			}
		default:
			return urlParts{}, bad("The URL option " + key + " is not supported; set it on the connection instead.")
		}
	}
	return p, nil
}

func tlsFromURL(v string) string {
	switch strings.ToLower(v) {
	case "disable", "disabled", "false":
		return "disable"
	case "prefer", "preferred":
		return "prefer"
	case "require", "required", "true":
		return "require"
	case "verify-full", "verify_identity":
		return "verify-full"
	}
	return ""
}
