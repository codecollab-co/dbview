// Package mysql is the MySQL driver, built on go-sql-driver/mysql.
//
// Three choices matter for safety. Multi-statement mode stays off, so the server
// itself refuses stacked statements. The session's sql_mode loses
// NO_BACKSLASH_ESCAPES and ANSI_QUOTES, so the Guard reads strings and
// identifiers the way the server does. And a cancelled statement is stopped with
// KILL QUERY from a second connection, because the library's own cancellation
// closes the connection.
package mysql

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	gomysql "github.com/go-sql-driver/mysql"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// Type describes MySQL in the registry.
var Type = driver.DatabaseType{ID: "mysql", Name: "MySQL", DefaultPort: 3306, Dialect: domain.DialectMySQL}

// Driver opens MySQL sessions. MariaDB speaks the same protocol, so driver/mariadb
// reuses this driver with MariaDB set; the two differ only where the server does
// (sequences, system-versioned tables, column default text, error numbers).
type Driver struct{ MariaDB bool }

// modeName matches one sql_mode flag. Flags are put back into a SET statement,
// so anything else is refused rather than quoted.
var modeName = regexp.MustCompile(`^[A-Z_0-9]+$`)

// Open connects, then prepares the session: safe sql_mode, and read-only when asked.
func (d Driver) Open(ctx context.Context, cfg driver.OpenConfig) (driver.Session, error) {
	mc := gomysql.NewConfig()
	mc.User, mc.Passwd = cfg.User, cfg.Secret.Reveal()
	mc.Net, mc.Addr = "tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	mc.DBName = cfg.Database
	mc.Timeout = 10 * time.Second
	mc.TLSConfig = tlsName(cfg.TLS)
	mc.ConnectionAttributes = "program_name:dbview"
	connector, err := gomysql.NewConnector(mc)
	if err != nil {
		return nil, errs.Wrap(errs.InvalidArgument, "The connection settings are not valid.", err)
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		_ = db.Close()
		return nil, errs.From(mapErr(err, true)).WithDetail(mc.Addr)
	}
	s := &session{db: db, conn: conn, connector: connector, mariadb: d.MariaDB}
	if err := s.prepare(ctx, cfg.ReadOnly); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// tlsName maps DBView's TLS modes to the library's names. "require" encrypts
// without checking the certificate, as in PostgreSQL.
func tlsName(m domain.TLSMode) string {
	switch m {
	case domain.TLSDisable:
		return "false"
	case domain.TLSRequire:
		return "skip-verify"
	case domain.TLSVerifyFull:
		return "true"
	}
	return "preferred"
}

// session is one connection. mu lets one statement run at a time.
type session struct {
	mu        sync.Mutex
	db        *sql.DB
	conn      *sql.Conn
	connector sqldriver.Connector
	id        uint64 // CONNECTION_ID(), the target of KILL QUERY
	mariadb   bool
}

func (s *session) prepare(ctx context.Context, readOnly bool) error {
	if err := s.conn.QueryRowContext(ctx, `SELECT CONNECTION_ID()`).Scan(&s.id); err != nil {
		return mapErr(err, true)
	}
	var mode string
	if err := s.conn.QueryRowContext(ctx, `SELECT @@SESSION.sql_mode`).Scan(&mode); err != nil {
		return mapErr(err, true)
	}
	var keep []string
	for _, m := range strings.Split(mode, ",") {
		switch m {
		case "", "NO_BACKSLASH_ESCAPES", "ANSI_QUOTES", "ORACLE": // MariaDB's ORACLE mode makes BEGIN open a block
			continue
		}
		if !modeName.MatchString(m) {
			return errs.Newf(errs.NotSupported, "The server's sql_mode has an unexpected value %q.", m)
		}
		keep = append(keep, m)
	}
	if _, err := s.conn.ExecContext(ctx, `SET SESSION sql_mode = '`+strings.Join(keep, ",")+`'`); err != nil {
		return mapErr(err, true)
	}
	if readOnly {
		if _, err := s.conn.ExecContext(ctx, `SET SESSION TRANSACTION READ ONLY`); err != nil {
			return mapErr(err, true)
		}
	}
	return nil
}

// mapErr turns a library or network error into a coded error. opening is true
// while connecting, when an unrecognised error most likely means "cannot reach it".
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
	var me *gomysql.MySQLError
	if errors.As(err, &me) {
		detail := "MySQL error " + strconv.Itoa(int(me.Number))
		switch me.Number {
		case 1045, 1698: // access denied
			return errs.Wrap(errs.AuthFailed, "The server rejected the user name or password.", err).
				WithHint("Check the user and password.")
		case 1049: // unknown database
			if opening {
				return errs.Wrap(errs.ConnFailed, "The database does not exist on this server.", err).WithHint("Check the database name.")
			}
			return errs.Wrap(errs.NotFound, me.Message, err)
		case 1146, 1051, 1109, 1305, 1360, 4091: // unknown table, unknown table in drop, unknown table in field list, unknown routine, unknown trigger, unknown sequence (MariaDB)
			return errs.Wrap(errs.NotFound, me.Message, err)
		case 1792, 1290, 1836: // read-only transaction, --read-only server, read-only mode
			return errs.Wrap(errs.ReadonlyBlocked, "The database refused the change because this connection is read-only.", err).
				WithHint("Use a connection in ask or full mode, or a database account that may write.").WithRisk("write")
		case 1044, 1142, 1143, 1227, 1370, 1410: // privilege errors
			return errs.Wrap(errs.PermissionDenied, me.Message, err)
		case 1317: // query interrupted (KILL QUERY)
			return errs.Wrap(errs.Cancelled, "The operation was cancelled.", err)
		case 3024: // max_execution_time exceeded
			return errs.Wrap(errs.Timeout, "The statement took longer than the server's limit.", err)
		case 1969: // MariaDB max_statement_time exceeded
			if strings.Contains(me.Message, "max_statement_time") {
				return errs.Wrap(errs.Timeout, "The statement took longer than the server's limit.", err)
			}
		case 1062, 1048, 1451, 1452, 1216, 1217, 3819, 1169:
			return errs.Wrap(errs.ConstraintViolation, me.Message, err).WithDetail(detail)
		case 1050, 1007, 1061, 1304, 1359: // table, database, key name, routine, trigger already exists
			return errs.Wrap(errs.Conflict, me.Message, err).WithDetail(detail)
		case 1064, 1054, 1052, 1065, 1060, 1063:
			return errs.Wrap(errs.SyntaxError, me.Message, err).WithDetail(detail)
		}
		return errs.Wrap(errs.DatabaseError, me.Message, err).WithDetail(detail)
	}
	if opening {
		return errs.Wrap(errs.ConnFailed, "Could not connect to the server.", err).
			WithHint("Check the host and port, that the server is running, and the TLS setting.").AsRetryable()
	}
	return errs.Wrap(errs.ConnFailed, "The connection to the server was lost.", err).AsRetryable()
}

func (s *session) Ping(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return mapErr(s.conn.PingContext(ctx), false)
}

func (s *session) ServerInfo(ctx context.Context) (driver.ServerInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var v string
	if err := s.conn.QueryRowContext(ctx, `SELECT VERSION()`).Scan(&v); err != nil {
		return driver.ServerInfo{}, mapErr(err, false)
	}
	product := "MySQL"
	if strings.Contains(v, "MariaDB") {
		product = "MariaDB"
	}
	return driver.ServerInfo{Product: product, Version: v}, nil
}

func (s *session) Meta() driver.MetadataReader { return meta{s} }

func (s *session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return errors.Join(s.conn.Close(), s.db.Close())
}

// kill stops the statement running on this session, using a second connection.
// KILL QUERY ends the statement but keeps the connection usable.
func (s *session) kill() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db := sql.OpenDB(s.connector)
	defer func() { _ = db.Close() }()
	_, _ = db.ExecContext(ctx, `KILL QUERY `+strconv.FormatUint(s.id, 10))
}
