package er_test

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/er"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/testkit"
	"github.com/codecollab-co/dbview/secret"
	"github.com/codecollab-co/dbview/store"

	_ "modernc.org/sqlite"
)

type target struct {
	name, typeID, env string
	dialect           domain.Dialect
}

var targets = []target{
	{"postgres", "postgres", "DBVIEW_TEST_PG", domain.DialectPostgres},
	{"mysql", "mysql", "DBVIEW_TEST_MYSQL", domain.DialectMySQL},
	{"mariadb", "mariadb", "DBVIEW_TEST_MARIADB", domain.DialectMariaDB},
	{"sqlite", "sqlite", "", domain.DialectSQLite},
}

const schemaSQL = `CREATE TABLE customers (id INTEGER PRIMARY KEY, email VARCHAR(80) NOT NULL, CONSTRAINT customers_email_key UNIQUE (email))
;;
CREATE TABLE profiles (id INTEGER PRIMARY KEY, customer_id INTEGER NOT NULL, bio VARCHAR(200), CONSTRAINT profiles_customer_key UNIQUE (customer_id), CONSTRAINT profiles_customer_fk FOREIGN KEY (customer_id) REFERENCES customers (id))
;;
CREATE TABLE orders (id INTEGER PRIMARY KEY, customer_id INTEGER, coupon_id INTEGER, CONSTRAINT orders_customer_fk FOREIGN KEY (customer_id) REFERENCES customers (id))
;;
CREATE TABLE order_items (order_id INTEGER NOT NULL, line INTEGER NOT NULL, PRIMARY KEY (order_id, line), CONSTRAINT oi_order_fk FOREIGN KEY (order_id) REFERENCES orders (id))
;;
CREATE VIEW v_orders AS SELECT id FROM orders`

type lab struct {
	svc  *er.Service
	name string // connection name
	db   *store.DB
	conn domain.Connection
	// schema is "" for the default.
}

func newLab(t *testing.T, tgt target) *lab {
	t.Helper()
	ctx := context.Background()
	repo := testkit.NewRepo()
	conns := conn.New(repo, secret.NewMemory(), app.Registry(), &testkit.SeqIDs{}, time.Now)
	var c domain.Connection
	var pw domain.Secret
	var exec func(string)
	if tgt.env == "" {
		path := filepath.Join(t.TempDir(), "er.db")
		c = domain.Connection{Name: "lab", TypeID: "sqlite", Database: path, Mode: domain.ModeFull}
		db, err := sql.Open("sqlite", "file:"+path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		exec = func(s string) {
			if _, err := db.Exec(s); err != nil {
				t.Fatalf("%s: %v", s, err)
			}
		}
	} else {
		raw := os.Getenv(tgt.env)
		if raw == "" {
			t.Skip(tgt.env + " is not set")
		}
		u, _ := url.Parse(raw)
		p, _ := u.User.Password()
		port, _ := strconv.Atoi(u.Port())
		pw = domain.Secret(p)
		name := "w2_er_model_" + tgt.name
		admin := domain.Connection{Name: "admin", TypeID: tgt.typeID, Host: u.Hostname(), Port: port, Database: u.Path[1:], User: u.User.Username(), Mode: domain.ModeFull, TLS: domain.TLSDisable}
		if _, err := conns.Save(ctx, conn.SaveInput{Connection: admin, Password: &pw}); err != nil {
			t.Fatal(err)
		}
		run := func(db, sql string) {
			ac, _ := conns.Resolve(ctx, "admin")
			sess, err := conns.Open(ctx, ac, db, "")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = sess.Close() }()
			cur, err := sess.Query(ctx, driver.Statement{SQL: sql})
			if err != nil {
				t.Fatalf("%s: %v", sql, err)
			}
			for done := false; !done; {
				if _, done, err = cur.Next(10); err != nil {
					t.Fatalf("%s: %v", sql, err)
				}
			}
			_ = cur.Close()
		}
		q := `"`
		if tgt.dialect != domain.DialectPostgres {
			q = "`"
		}
		run("", "DROP DATABASE IF EXISTS "+q+name+q)
		run("", "CREATE DATABASE "+q+name+q)
		t.Cleanup(func() { run("", "DROP DATABASE IF EXISTS "+q+name+q) })
		c = admin
		c.Name, c.Database = "lab", name
		exec = func(s string) { run(name, s) }
	}
	if _, err := conns.Save(ctx, conn.SaveInput{Connection: c, Password: &pw}); err != nil {
		t.Fatal(err)
	}
	for _, s := range strings.Split(schemaSQL, "\n;;\n") {
		exec(s)
	}
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &lab{svc: er.New(conns, db.ERDiagrams(), &testkit.SeqIDs{}, time.Now), name: "lab", db: db, conn: c}
}

func rel(m er.Model, child string) *er.Relation {
	for i := range m.Relations {
		if m.Relations[i].Child == child {
			return &m.Relations[i]
		}
	}
	return nil
}

func names(m er.Model) []string {
	var out []string
	for _, t := range m.Tables {
		out = append(out, t.Name)
	}
	slices.Sort(out)
	return out
}

// Tables, keys and relationships come from the real foreign keys; the cardinality follows unique and nullable.
func TestModel(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt)
			m, err := l.svc.Model(context.Background(), er.Request{Connection: l.name})
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(names(m), ","); got != "customers,order_items,orders,profiles" {
				t.Fatalf("tables: %s", got)
			}
			if len(m.Relations) != 3 || len(m.Outside) != 0 || len(m.Missing) != 0 {
				t.Fatalf("relations %d outside %d missing %d", len(m.Relations), len(m.Outside), len(m.Missing))
			}
			o := rel(m, "orders") // nullable key, not unique: zero or one parent, many children
			if o == nil || o.Parent != "customers" || !o.ParentOptional || !o.ChildMany {
				t.Errorf("orders relation: %+v", o)
			}
			p := rel(m, "profiles") // not null and unique: exactly one parent, one child
			if p == nil || p.ParentOptional || p.ChildMany {
				t.Errorf("profiles relation: %+v", p)
			}
			i := rel(m, "order_items") // part of the primary key, not unique alone
			if i == nil || i.ParentOptional || !i.ChildMany {
				t.Errorf("order_items relation: %+v", i)
			}
			for _, tb := range m.Tables {
				if tb.Name != "orders" {
					continue
				}
				for _, c := range tb.Columns {
					switch c.Name {
					case "id":
						if !c.PrimaryKey || c.Nullable {
							t.Errorf("id: %+v", c)
						}
					case "customer_id":
						if !c.ForeignKey || !c.Nullable || c.Type == "" {
							t.Errorf("customer_id: %+v", c)
						}
					case "coupon_id":
						if c.ForeignKey {
							t.Errorf("coupon_id is not a key: %+v", c)
						}
					}
				}
			}
		})
	}
}

// A chosen set leaves out relations to tables that are not in it, says where they lead, and names what is missing.
func TestModelOfChosenTables(t *testing.T) {
	for _, tgt := range targets {
		t.Run(tgt.name, func(t *testing.T) {
			l := newLab(t, tgt)
			m, err := l.svc.Model(context.Background(), er.Request{Connection: l.name, Tables: []string{"orders", "order_items", "nope"}, Views: true})
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(names(m), ","); got != "order_items,orders" {
				t.Fatalf("tables: %s", got)
			}
			if len(m.Relations) != 1 || m.Relations[0].Child != "order_items" || len(m.Outside) != 1 || m.Outside[0].Parent != "customers" {
				t.Fatalf("relations %+v outside %+v", m.Relations, m.Outside)
			}
			if len(m.Missing) != 1 || m.Missing[0] != "nope" {
				t.Fatalf("missing: %v", m.Missing)
			}
			v, err := l.svc.Model(context.Background(), er.Request{Connection: l.name, Tables: []string{"v_orders"}, Views: true})
			if err != nil || len(v.Tables) != 1 || v.Tables[0].Kind != "view" {
				t.Fatalf("view: %+v %v", v.Tables, err)
			}
			if _, err := l.svc.Model(context.Background(), er.Request{Connection: "nope"}); errs.CodeOf(err) != errs.NotFound {
				t.Fatalf("unknown connection: %v", err)
			}
		})
	}
}
