package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/contract"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/driver"
)

// maxResponseBytes bounds an answer from the runtime.
const maxResponseBytes = 512 << 20

// DialOptions say where the runtime is and how to prove who we are.
type DialOptions struct {
	Socket string
	Tokens Tokens
	// OwnerUID is the user who must own the socket; nil means the current user.
	OwnerUID *int
}

// Client calls a running runtime. It implements Core, so a command cannot tell
// it from the in-process services.
type Client struct {
	socket string
	token  domain.Secret
	http   *http.Client
}

var _ Core = (*Client)(nil)

// Dial connects to the runtime and checks that it answers with our token. It
// returns ErrNotRunning when there is no socket, nobody listens on it, or no
// token is stored. The token is sent only to a socket that we own and that
// other users cannot reach, so a socket planted by someone else never sees it.
func Dial(ctx context.Context, o DialOptions) (*Client, error) {
	fi, err := os.Lstat(o.Socket)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotRunning
	}
	if err != nil {
		return nil, errs.Wrap(errs.Internal, "Could not look at the runtime socket.", err)
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return nil, errs.New(errs.PermissionDenied, "The runtime socket path is not a socket.").WithDetail(o.Socket)
	}
	uid := currentUID()
	if o.OwnerUID != nil {
		uid = *o.OwnerUID
	}
	if err := requirePrivate(fi, uid, "runtime socket"); err != nil {
		return nil, err
	}
	token, err := o.Tokens.Get(TokenRef(o.Socket))
	if errs.CodeOf(err) == errs.NotFound {
		return nil, ErrNotRunning
	}
	if err != nil {
		return nil, errs.Wrap(errs.SecretUnavailable, "Could not read the runtime token.", err)
	}
	c := &Client{socket: o.Socket, token: token, http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", o.Socket)
		},
	}}}
	st, err := c.Status(ctx)
	if err != nil {
		return nil, err // ErrNotRunning for a stale socket, PERMISSION_DENIED for a wrong token
	}
	if st.ContractVersion != contract.Version { // before any command or data is sent
		return nil, errs.Newf(errs.NotSupported, "The runtime (version %s) speaks contract %d; this dbview speaks contract %d.",
			st.Version, st.ContractVersion, contract.Version).WithHint("Run `dbview runtime stop`, then `dbview runtime start`.")
	}
	return c, nil
}

// Close drops idle connections.
func (c *Client) Close() { c.http.CloseIdleConnections() }

// call sends one method. The result is decoded even when the call failed, so a
// partly finished run still comes back with its error.
func (c *Client) call(ctx context.Context, method string, params, out any) error {
	body, err := json.Marshal(request{Method: method, Params: mustRaw(params)})
	if err != nil {
		return errs.Wrap(errs.Internal, "Could not encode the request.", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://runtime/v1/call", bytes.NewReader(body))
	if err != nil {
		return errs.Wrap(errs.Internal, "Could not build the request.", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token.Reveal())
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return errs.From(ctx.Err())
		}
		if isRefused(err) {
			return ErrNotRunning
		}
		return errs.Wrap(errs.ConnFailed, "The DBView runtime did not answer.", err).WithHint("Run `dbview runtime status`.")
	}
	defer func() { _ = resp.Body.Close() }()
	var env envelope
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&env); err != nil {
		return errs.Wrap(errs.ConnFailed, "The DBView runtime sent an answer that could not be read.", err)
	}
	if out != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return errs.Wrap(errs.Internal, "The DBView runtime sent a result that could not be read.", err)
		}
	}
	if env.Error != nil {
		return env.Error.err()
	}
	if resp.StatusCode != http.StatusOK {
		return errs.Newf(errs.ConnFailed, "The DBView runtime answered with status %d.", resp.StatusCode)
	}
	return nil
}

func mustRaw(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		panic("runtime: parameters cannot be encoded: " + err.Error()) // callers pass plain structs
	}
	return raw
}

// Status asks the runtime about itself.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var st Status
	err := c.call(ctx, "runtime.status", nil, &st)
	return st, err
}

// Shutdown asks the runtime to stop.
func (c *Client) Shutdown(ctx context.Context) error {
	return c.call(ctx, "runtime.shutdown", nil, nil)
}

// Call sends a method the runtime was extended with (for example mcp.reload).
func (c *Client) Call(ctx context.Context, method string, params, out any) error {
	return c.call(ctx, method, params, out)
}

// Types lists the supported database types.
func (c *Client) Types(ctx context.Context) ([]driver.DatabaseType, error) {
	var out []driver.DatabaseType
	return out, c.call(ctx, "types", nil, &out)
}

// ListConnections lists the saved connections.
func (c *Client) ListConnections(ctx context.Context) ([]domain.Connection, error) {
	var out []domain.Connection
	return out, c.call(ctx, "connections.list", nil, &out)
}

// ResolveConnection finds a connection by id or name.
func (c *Client) ResolveConnection(ctx context.Context, ref string) (domain.Connection, error) {
	var out domain.Connection
	return out, c.call(ctx, "connections.resolve", refParams{Ref: ref}, &out)
}

// SaveConnection creates or updates a connection. The password travels as text
// over the private socket; it is a Secret everywhere else.
func (c *Client) SaveConnection(ctx context.Context, in conn.SaveInput) (domain.Connection, error) {
	p := saveParams{Connection: in.Connection, ExpectedUpdatedAt: in.ExpectedUpdatedAt}
	if in.Password != nil {
		s := in.Password.Reveal()
		p.Password = &s
	}
	var out domain.Connection
	return out, c.call(ctx, "connections.save", p, &out)
}

// DeleteConnection removes a connection.
func (c *Client) DeleteConnection(ctx context.Context, id domain.ConnectionID) error {
	return c.call(ctx, "connections.delete", map[string]any{"id": id}, nil)
}

// TestConnection connects and reports each step.
func (c *Client) TestConnection(ctx context.Context, cn domain.Connection) (conn.TestReport, error) {
	var w testReport
	err := c.call(ctx, "connections.test", map[string]any{"connection": cn}, &w)
	return w.report(), err
}

// Databases lists the databases of a connection.
func (c *Client) Databases(ctx context.Context, ref string) ([]domain.Catalog, error) {
	var out []domain.Catalog
	return out, c.call(ctx, "schema.databases", refParams{Ref: ref}, &out)
}

// Schemas lists the schemas of a database.
func (c *Client) Schemas(ctx context.Context, ref, database string) ([]domain.Schema, error) {
	var out []domain.Schema
	return out, c.call(ctx, "schema.schemas", refParams{Ref: ref, Database: database}, &out)
}

// Objects lists tables, views or sequences.
func (c *Client) Objects(ctx context.Context, ref, database, schema string, kind domain.ObjectKind) ([]domain.ObjectRef, error) {
	var out []domain.ObjectRef
	return out, c.call(ctx, "schema.objects", refParams{Ref: ref, Database: database, Schema: schema, Kind: string(kind)}, &out)
}

// Table describes one table or view.
func (c *Client) Table(ctx context.Context, ref, database, schema, name string) (domain.TableDetail, error) {
	var out domain.TableDetail
	return out, c.call(ctx, "schema.table", refParams{Ref: ref, Database: database, Schema: schema, Name: name}, &out)
}

// DDL returns the CREATE statements of one object.
func (c *Client) DDL(ctx context.Context, ref, database string, obj domain.ObjectRef) (schema.DDL, error) {
	var out schema.DDL
	return out, c.call(ctx, "schema.ddl", map[string]any{"ref": ref, "database": database, "object": obj}, &out)
}

// Search finds objects (and columns) by name.
func (c *Client) Search(ctx context.Context, ref string, q schema.SearchQuery) (schema.SearchResult, error) {
	var out schema.SearchResult
	return out, c.call(ctx, "schema.search", searchParams{Ref: ref, Database: q.Database, Schema: q.Schema, Text: q.Text, Kinds: q.Kinds, Columns: q.Columns, Limit: q.Limit}, &out)
}

// Run runs SQL through the Guard in the runtime, as the CLI.
func (c *Client) Run(ctx context.Context, req query.RunRequest) (query.RunResult, error) {
	var w wireRunResult
	err := c.call(ctx, "query.run", req, &w)
	return w.result(), err
}

// History lists recent statements.
func (c *Client) History(ctx context.Context, connection string, limit int) ([]query.HistoryEntry, error) {
	var out []query.HistoryEntry
	return out, c.call(ctx, "query.history", historyParams{Connection: connection, Limit: limit}, &out)
}

// Stop shuts the runtime down and waits until its socket is gone.
func Stop(ctx context.Context, o DialOptions) error {
	c, err := Dial(ctx, o)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Shutdown(ctx); err != nil {
		return err
	}
	for {
		if _, err := os.Lstat(o.Socket); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		select {
		case <-ctx.Done():
			return errs.New(errs.Timeout, "The runtime did not stop in time.")
		case <-time.After(50 * time.Millisecond):
		}
	}
}
