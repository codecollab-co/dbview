// Package pg is the PostgreSQL driver, built on pgx.
package pg

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// Type is the registry entry for PostgreSQL.
var Type = driver.DatabaseType{ID: "postgres", Name: "PostgreSQL", DefaultPort: 5432, Dialect: domain.DialectPostgres}

// Driver opens PostgreSQL sessions.
type Driver struct{}

// connectTimeout bounds the network part of connecting.
const connectTimeout = 10 * time.Second

// Open connects to the server. The session is bound to cfg.Database.
func (Driver) Open(ctx context.Context, cfg driver.OpenConfig) (driver.Session, error) {
	cc, err := pgx.ParseConfig(buildURL(cfg))
	if err != nil {
		// The parser error can quote the URL, so keep it out of the message.
		return nil, errs.Wrap(errs.InvalidArgument, "The connection settings could not be used.", err).
			WithHint("Check the host, port, user and database for unusual characters.")
	}
	cc.ConnectTimeout = connectTimeout
	cc.RuntimeParams["application_name"] = "DBView"
	if cfg.ReadOnly {
		cc.RuntimeParams["default_transaction_read_only"] = "on"
	}
	if cfg.Schema != "" {
		cc.RuntimeParams["search_path"] = `"` + strings.ReplaceAll(cfg.Schema, `"`, `""`) + `"`
	}
	// Spike C: with the default handler a cancelled query closes the connection.
	// A cancel request keeps it usable.
	cc.BuildContextWatcherHandler = func(c *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.CancelRequestContextWatcherHandler{Conn: c, DeadlineDelay: 5 * time.Second}
	}
	conn, err := pgx.ConnectConfig(ctx, cc)
	if err != nil {
		return nil, errs.From(mapErr(err, true)).WithDetail(net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)))
	}
	return &session{conn: conn}, nil
}

// buildURL assembles a connection URL with proper escaping, so passwords and
// names with special characters cannot change its meaning.
func buildURL(cfg driver.OpenConfig) string {
	u := url.URL{
		Scheme: "postgres",
		Host:   net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Path:   "/" + cfg.Database,
	}
	if cfg.User != "" {
		u.User = url.UserPassword(cfg.User, cfg.Secret.Reveal())
	}
	mode := string(cfg.TLS)
	if mode == "" {
		mode = string(domain.TLSPrefer)
	}
	u.RawQuery = url.Values{"sslmode": {mode}}.Encode()
	return u.String()
}

// mapErr turns a pgx or network error into a coded error. opening is true while
// connecting, when an unrecognised error most likely means "cannot reach it".
func mapErr(err error, opening bool) error {
	if err == nil {
		return nil
	}
	var coded *errs.Error
	if errors.As(err, &coded) {
		return coded
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return errs.From(err)
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch {
		case pe.Code == "28P01" || pe.Code == "28000":
			return errs.Wrap(errs.AuthFailed, "The server rejected the user name or password.", err).
				WithHint("Check the user and password.")
		case pe.Code == "3D000":
			return errs.Wrap(errs.ConnFailed, "The database does not exist on this server.", err).
				WithHint("Check the database name.")
		case pe.Code == "42P01" || pe.Code == "3F000":
			return errs.Wrap(errs.NotFound, pe.Message, err)
		case pe.Code == "25006": // read_only_sql_transaction
			return errs.Wrap(errs.ReadonlyBlocked, "The database refused the change because this connection is read-only.", err).
				WithHint("Use a connection in ask or full mode, or a database account that may write.").WithRisk("write")
		case pe.Code == "42P07" || pe.Code == "42710" || pe.Code == "42P04" || pe.Code == "42P06" || pe.Code == "42723" || pe.Code == "42701": // already exists
			return errs.Wrap(errs.Conflict, pe.Message, err).WithDetail("SQLSTATE " + pe.Code)
		case pe.Code == "42501":
			return errs.Wrap(errs.PermissionDenied, pe.Message, err)
		case pe.Code == "57014":
			return errs.Wrap(errs.Cancelled, "The operation was cancelled.", err)
		case len(pe.Code) >= 2 && pe.Code[:2] == "23":
			return errs.Wrap(errs.ConstraintViolation, pe.Message, err).WithDetail("SQLSTATE " + pe.Code)
		case len(pe.Code) >= 2 && pe.Code[:2] == "42":
			return errs.Wrap(errs.SyntaxError, pe.Message, err).WithDetail("SQLSTATE " + pe.Code)
		}
		return errs.Wrap(errs.DatabaseError, pe.Message, err).WithDetail("SQLSTATE " + pe.Code)
	}
	if opening {
		return errs.Wrap(errs.ConnFailed, "Could not connect to the server.", err).
			WithHint("Check the host and port, that the server is running, and the TLS setting.").AsRetryable()
	}
	return errs.Wrap(errs.ConnFailed, "The connection to the server was lost.", err).AsRetryable()
}

type session struct {
	mu   sync.Mutex // one statement at a time on a pgx connection
	conn *pgx.Conn
}

func (s *session) Ping(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return mapErr(s.conn.Ping(ctx), false)
}

func (s *session) ServerInfo(ctx context.Context) (driver.ServerInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var v string
	if err := s.conn.QueryRow(ctx, `SHOW server_version`).Scan(&v); err != nil {
		return driver.ServerInfo{}, mapErr(err, false)
	}
	return driver.ServerInfo{Product: "PostgreSQL", Version: v}, nil
}

func (s *session) Meta() driver.MetadataReader { return meta{s} }

func (s *session) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn.Close(ctx)
}
