// Package hardening_test proves, on the real test servers, that the inputs of the independent security review
// (_plan_docs/agents/reviewer.md) are now stopped: the original text goes through the guard and the real driver,
// the way a caller would send it. Each test skips when its server is not configured (see the Makefile).
package hardening_test

import (
	"context"
	"database/sql"
	"net"
	"net/url"
	"os"
	"strconv"
	"testing"

	gomysql "github.com/go-sql-driver/mysql"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
)

var ctx = context.Background()

func config(t *testing.T, env string) driver.OpenConfig {
	t.Helper()
	raw := os.Getenv(env)
	if raw == "" {
		t.Skip(env + " is not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	pass, _ := u.User.Password()
	return driver.OpenConfig{
		Host: u.Hostname(), Port: port, User: u.User.Username(), Secret: domain.Secret(pass),
		Database: u.Path[1:], TLS: domain.TLSDisable,
	}
}

func open(t *testing.T, d driver.Driver, cfg driver.OpenConfig) driver.Session {
	t.Helper()
	s, err := d.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// exec runs sql through the driver with no guard in front, for fixtures.
func exec(t *testing.T, s driver.Session, sqlText string) {
	t.Helper()
	if _, err := fetch(s, sqlText); err != nil {
		t.Fatalf("%s: %v", sqlText, err)
	}
}

func fetch(s driver.Session, sqlText string) ([]domain.Row, error) {
	cur, err := s.Query(ctx, driver.Statement{SQL: sqlText})
	if err != nil {
		return nil, err
	}
	defer func() { _ = cur.Close() }()
	var all []domain.Row
	for {
		rows, done, err := cur.Next(500)
		all = append(all, rows...)
		if err != nil || done {
			return all, err
		}
	}
}

func count(t *testing.T, s driver.Session, table string) int64 {
	t.Helper()
	rows, err := fetch(s, "SELECT count(*) FROM "+table)
	if err != nil || len(rows) != 1 {
		t.Fatalf("count %s: %v %v", table, rows, err)
	}
	return rows[0][0].Int
}

// guarded sends text the way the query service does: the guard judges it for caller and mode, and only when it
// allows every statement does the driver run them one by one. blocked reports a guard refusal.
func guarded(t *testing.T, s driver.Session, d domain.Dialect, c guard.Caller, mode domain.AccessMode, text string) (blocked bool, err error) {
	t.Helper()
	dec, err := guard.Check(c, mode, d, text)
	if err != nil {
		t.Fatal(err)
	}
	if dec.Verdict != guard.Allow {
		return true, nil
	}
	for _, st := range dec.Statements {
		if _, err := fetch(s, st.SQL); err != nil {
			return false, err
		}
	}
	return false, nil
}

// mysqlAdmin opens a plain database/sql handle for fixtures and checks outside the driver under test.
func mysqlAdmin(t *testing.T, cfg driver.OpenConfig) *sql.DB {
	t.Helper()
	mc := gomysql.NewConfig()
	mc.User, mc.Passwd, mc.Net, mc.Addr, mc.DBName = cfg.User, cfg.Secret.Reveal(), "tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)), cfg.Database
	c, err := gomysql.NewConnector(mc)
	if err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(c)
	t.Cleanup(func() { _ = db.Close() })
	return db
}
