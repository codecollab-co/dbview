package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/contract"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
)

// ToolNames lists the tools in a fixed order. There is no approve tool, and no
// tool that creates, changes or deletes a connection.
var ToolNames = []string{
	"list_connections", "get_connection", "list_databases", "list_schemas", "list_tables",
	"describe_table", "get_ddl", "run_query", "explain_query", "describe_capabilities",
}

// kindProp is the object kind argument of list_tables and get_ddl.
var kindProp = map[string]any{"type": "string", "enum": []string{"table", "view", "materialized_view", "sequence", "function", "procedure", "trigger", "index", "type"},
	"description": "Default: table."}

type toolDef struct {
	name, desc string
	readOnly   bool
	schema     map[string]any
	run        func(s *service, ctx context.Context, args json.RawMessage) (any, error)
}

func obj(required []string, props map[string]any) map[string]any {
	m := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func str(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "maxLength": 200}
}

var (
	pConn   = str("Connection name or id, from list_connections.")
	pDB     = str("Database name. Default: the connection's own database.")
	pSchema = str("Schema name. Default: the connection's default schema.")
)

func tools() []toolDef {
	return []toolDef{
		{"list_connections", "List the connections you may use: id, name, type, environment, access mode and your policy.", true,
			obj(nil, map[string]any{}), (*service).listConnections},
		{"get_connection", "Show the non-secret details of one connection.", true,
			obj([]string{"connection"}, map[string]any{"connection": pConn}), (*service).getConnection},
		{"list_databases", "List the databases on the server behind a connection.", true,
			obj([]string{"connection"}, map[string]any{"connection": pConn}), (*service).listDatabases},
		{"list_schemas", "List the schemas of a database.", true,
			obj([]string{"connection"}, map[string]any{"connection": pConn, "database": pDB}), (*service).listSchemas},
		{"list_tables", "List the objects of one kind in a schema: tables, views, materialized views, sequences, functions, procedures, triggers, indexes or types. A kind the database does not have gives an empty list.", true,
			obj([]string{"connection"}, map[string]any{"connection": pConn, "database": pDB, "schema": pSchema,
				"kind": kindProp}),
			(*service).listTables},
		{"describe_table", "Show a table or view: columns (with auto-increment and generated columns), primary key, indexes, foreign keys, unique and check constraints, comments, owner, engine and size estimates. A field the database does not have is left out.", true,
			obj([]string{"connection", "table"}, map[string]any{"connection": pConn, "database": pDB, "schema": pSchema, "table": str("Table or view name.")}),
			(*service).describeTable},
		{"get_ddl", "Get the CREATE statements of an object as the database writes them (PostgreSQL: rebuilt from the system catalogs), with indexes, constraints and comments for a table.", true,
			obj([]string{"connection", "table"}, map[string]any{"connection": pConn, "database": pDB, "schema": pSchema,
				"table": str("Name of the object (a table or view unless kind says otherwise)."), "kind": kindProp,
				"args": str("Argument types of a function or procedure, such as \"integer, text\", to pick one overload."),
				"on":   str("The table a trigger or index belongs to, when two tables have one of that name.")}),
			(*service).getDDL},
		{"run_query", "Run one SQL statement. Reads run at once, up to 1000 rows. A write is blocked unless the connection allows agents to write with approval: then you get NEEDS_APPROVAL and an approvalId; wait for the user to approve it, then call again with the same SQL and the approvalId. You cannot approve it yourself.", false,
			obj([]string{"connection", "sql"}, map[string]any{
				"connection": pConn, "database": pDB, "schema": pSchema,
				"sql":        map[string]any{"type": "string", "description": "One SQL statement.", "maxLength": MaxSQLBytes},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": MaxRows, "description": "Most rows to return. Default 1000."},
				"timeoutMs":  map[string]any{"type": "integer", "minimum": 1, "maximum": MaxTimeout.Milliseconds(), "description": "Default 30000."},
				"approvalId": str("The id from an earlier NEEDS_APPROVAL answer, once the user approved it."),
			}), (*service).runQuery},
		{"explain_query", "Show the execution plan of one SQL statement without running it (no ANALYZE).", true,
			obj([]string{"connection", "sql"}, map[string]any{
				"connection": pConn, "database": pDB, "schema": pSchema,
				"sql": map[string]any{"type": "string", "description": "The statement to explain, without EXPLAIN.", "maxLength": MaxSQLBytes},
			}), (*service).explainQuery},
		{"describe_capabilities", "Show the contract version, supported database types and the limits of this server.", true,
			obj(nil, map[string]any{}), (*service).capabilities},
	}
}

// service holds the dependencies and the rate limiter behind the tools.
type service struct {
	Deps
	mu     sync.Mutex
	window time.Time
	calls  int
}

func (s *service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// allow is a fixed-window rate limit over all tool calls.
func (s *service) allow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now := s.now(); now.Sub(s.window) >= rateWindow {
		s.window, s.calls = now, 0
	}
	s.calls++
	return s.calls <= callsPerWindow
}

// NewServer builds the MCP server with every tool registered.
func NewServer(d Deps) *sdk.Server {
	s := &service{Deps: d}
	srv := sdk.NewServer(&sdk.Implementation{Name: "dbview", Version: d.Version}, nil)
	for _, t := range tools() {
		run := t.run
		srv.AddTool(&sdk.Tool{
			Name: t.name, Description: t.desc, InputSchema: t.schema,
			Annotations: &sdk.ToolAnnotations{ReadOnlyHint: t.readOnly},
		}, func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			if !s.allow() {
				return toolError(errs.New(errs.SessionBusy, "Too many tool calls; wait a few seconds.").AsRetryable()), nil
			}
			out, err := run(s, ctx, req.Params.Arguments)
			if err != nil {
				return toolError(err), nil
			}
			return toolOK(out), nil
		})
	}
	return srv
}

// withExtra adds fields to the error body (the approval id of NEEDS_APPROVAL).
type withExtra struct {
	err   error
	extra map[string]any
}

func (e withExtra) Error() string { return e.err.Error() }
func (e withExtra) Unwrap() error { return e.err }

func toolOK(out any) *sdk.CallToolResult {
	raw, err := json.Marshal(out)
	if err != nil {
		return toolError(errs.Wrap(errs.Internal, "Could not encode the result.", err))
	}
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(raw)}}, StructuredContent: json.RawMessage(raw)}
}

func toolError(err error) *sdk.CallToolResult {
	e := errs.From(err)
	body := map[string]any{"code": e.Code, "message": e.Message, "retryable": e.Retryable}
	// Detail is for the person at the terminal: host:port, key and file paths. An agent gets it only when it names the
	// argument that was wrong ("field: sql"); get_connection hides the same values on purpose.
	detail := ""
	if strings.HasPrefix(e.Detail, "field: ") {
		detail = e.Detail
	}
	for k, v := range map[string]string{"detail": detail, "hint": e.Hint, "nextAction": e.NextAction, "risk": e.Risk} {
		if v != "" {
			body[k] = v
		}
	}
	out := map[string]any{"error": body}
	var we withExtra
	if errors.As(err, &we) {
		for k, v := range we.extra {
			out[k] = v
		}
	}
	raw, _ := json.Marshal(out) // plain values only
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: string(raw)}}, StructuredContent: json.RawMessage(raw)}
}

// decode rejects unknown fields, like every adapter must.
func decode(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errs.Wrap(errs.InvalidArgument, "The arguments are not valid: "+err.Error(), err)
	}
	return nil
}

func need(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return errs.Newf(errs.InvalidArgument, "%s is required.", field).WithDetail("field: " + field)
	}
	if len(value) > 200 && field != "sql" {
		return errs.Newf(errs.InvalidArgument, "%s is too long.", field).WithDetail("field: " + field)
	}
	return nil
}

// allowed resolves the connection and refuses it when the agent policy is none.
func (s *service) allowed(ctx context.Context, ref string) (domain.Connection, guard.AgentPolicy, error) {
	if err := need("connection", ref); err != nil {
		return domain.Connection{}, "", err
	}
	c, err := s.Backend.ResolveConnection(ctx, ref)
	if err != nil {
		return domain.Connection{}, "", err
	}
	p, err := s.Policies.Policy(ctx, c.ID)
	if err != nil {
		return domain.Connection{}, "", err
	}
	if p != guard.PolicyRead && p != guard.PolicyWriteWithApproval {
		return domain.Connection{}, "", errs.New(errs.PermissionDenied, "Agents may not use this connection.").
			WithHint("The user can allow it with `dbview mcp policy <connection> read`.")
	}
	return c, p, nil
}

type connSummary struct {
	ID          domain.ConnectionID `json:"id"`
	Name        string              `json:"name"`
	Type        string              `json:"type"`
	Environment string              `json:"environment"`
	Mode        domain.AccessMode   `json:"mode"`
	AgentPolicy guard.AgentPolicy   `json:"agentPolicy"`
}

func summary(c domain.Connection, p guard.AgentPolicy) connSummary {
	return connSummary{ID: c.ID, Name: c.Name, Type: c.TypeID, Environment: c.Environment, Mode: c.Mode, AgentPolicy: p}
}

func (s *service) listConnections(ctx context.Context, _ json.RawMessage) (any, error) {
	all, err := s.Backend.ListConnections(ctx)
	if err != nil {
		return nil, err
	}
	items := []connSummary{}
	for _, c := range all {
		p, err := s.Policies.Policy(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		if p == guard.PolicyRead || p == guard.PolicyWriteWithApproval {
			items = append(items, summary(c, p))
		}
	}
	return map[string]any{"items": items}, nil
}

type connArgs struct {
	Connection string `json:"connection"`
	Database   string `json:"database"`
	Schema     string `json:"schema"`
}

func (s *service) getConnection(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		Connection string `json:"connection"`
	}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	c, p, err := s.allowed(ctx, a.Connection)
	if err != nil {
		return nil, err
	}
	// Host, port, user and database file path stay home: they are not for an AI.
	return struct {
		connSummary
		HasPassword bool           `json:"hasPassword"`
		TLS         domain.TLSMode `json:"tls"`
	}{summary(c, p), c.HasPassword(), c.TLS}, nil
}

func (s *service) listDatabases(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		Connection string `json:"connection"`
	}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	c, _, err := s.allowed(ctx, a.Connection)
	if err != nil {
		return nil, err
	}
	items, err := s.Backend.Databases(ctx, string(c.ID))
	return map[string]any{"items": items}, err
}

func (s *service) listSchemas(ctx context.Context, raw json.RawMessage) (any, error) {
	var a connArgs
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	c, _, err := s.allowed(ctx, a.Connection)
	if err != nil {
		return nil, err
	}
	items, err := s.Backend.Schemas(ctx, string(c.ID), a.Database)
	return map[string]any{"items": items}, err
}

func (s *service) listTables(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		connArgs
		Kind string `json:"kind"`
	}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	c, _, err := s.allowed(ctx, a.Connection)
	if err != nil {
		return nil, err
	}
	kind := domain.ObjectKind(a.Kind)
	if kind == "" {
		kind = domain.KindTable
	}
	items, err := s.Backend.Objects(ctx, string(c.ID), a.Database, a.Schema, kind)
	if err != nil {
		return nil, err
	}
	truncated := len(items) > MaxListItems
	if truncated {
		items = items[:MaxListItems]
	}
	return map[string]any{"items": items, "truncated": truncated}, nil
}

type tableArgs struct {
	connArgs
	Table string `json:"table"`
}

func (s *service) table(ctx context.Context, raw json.RawMessage) (domain.Connection, domain.TableDetail, error) {
	var a tableArgs
	if err := decode(raw, &a); err != nil {
		return domain.Connection{}, domain.TableDetail{}, err
	}
	if err := need("table", a.Table); err != nil {
		return domain.Connection{}, domain.TableDetail{}, err
	}
	c, _, err := s.allowed(ctx, a.Connection)
	if err != nil {
		return domain.Connection{}, domain.TableDetail{}, err
	}
	t, err := s.Backend.Table(ctx, string(c.ID), a.Database, a.Schema, a.Table)
	return c, t, err
}

func (s *service) describeTable(ctx context.Context, raw json.RawMessage) (any, error) {
	_, t, err := s.table(ctx, raw)
	return t, err
}

func (s *service) getDDL(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		tableArgs
		Kind string `json:"kind"`
		Args string `json:"args"`
		On   string `json:"on"`
	}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	if err := need("table", a.Table); err != nil {
		return nil, err
	}
	c, _, err := s.allowed(ctx, a.Connection)
	if err != nil {
		return nil, err
	}
	kind := domain.ObjectKind(a.Kind)
	if kind == "" {
		kind = domain.KindTable
	}
	d, err := s.Backend.DDL(ctx, string(c.ID), a.Database, domain.ObjectRef{Schema: a.Schema, Name: a.Table, Kind: kind, Args: a.Args, Table: a.On})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ddl": d.SQL, "source": d.Source}, nil
}

func (s *service) dialect(ctx context.Context, c domain.Connection) (domain.Dialect, error) {
	types, err := s.Backend.Types(ctx)
	if err != nil {
		return "", err
	}
	for _, t := range types {
		if t.ID == c.TypeID {
			return t.Dialect, nil
		}
	}
	return "", errs.Newf(errs.InvalidArgument, "Unknown database type %q.", c.TypeID)
}

type runArgs struct {
	connArgs
	SQL        string `json:"sql"`
	Limit      int    `json:"limit"`
	TimeoutMs  int64  `json:"timeoutMs"`
	ApprovalID string `json:"approvalId"`
}

// runOutput is what run_query and explain_query return.
type runOutput struct {
	Kind         string       `json:"kind"`
	Columns      []columnInfo `json:"columns"`
	Rows         []domain.Row `json:"rows"`
	RowCount     int          `json:"rowCount"`
	HasMore      bool         `json:"hasMore"`
	Truncated    bool         `json:"truncated"` // rows were cut to fit the byte limit
	RowsAffected *int64       `json:"rowsAffected,omitempty"`
	DurationMs   int64        `json:"durationMs"`
	Warnings     []string     `json:"warnings,omitempty"`
}

type columnInfo struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

func (s *service) runQuery(ctx context.Context, raw json.RawMessage) (any, error) {
	var a runArgs
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	return s.run(ctx, a, a.SQL, true)
}

func (s *service) explainQuery(ctx context.Context, raw json.RawMessage) (any, error) {
	var a runArgs
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	if a.ApprovalID != "" || a.Limit != 0 || a.TimeoutMs != 0 {
		return nil, errs.New(errs.InvalidArgument, "explain_query takes only connection, database, schema and sql.")
	}
	first := strings.ToLower(strings.TrimSpace(a.SQL))
	if strings.HasPrefix(first, "explain") || strings.HasPrefix(first, "analyze") || strings.HasPrefix(first, "(") {
		return nil, errs.New(errs.InvalidArgument, "Give the statement itself, without EXPLAIN or ANALYZE.").WithDetail("field: sql")
	}
	c, _, err := s.allowed(ctx, a.Connection)
	if err != nil {
		return nil, err
	}
	d, err := s.dialect(ctx, c)
	if err != nil {
		return nil, err
	}
	prefix := "EXPLAIN "
	if d == domain.DialectSQLite {
		prefix = "EXPLAIN QUERY PLAN "
	}
	// The Guard judges the combined text, so a write inside EXPLAIN is still a write.
	return s.run(ctx, a, prefix+a.SQL, false)
}

func (s *service) run(ctx context.Context, a runArgs, sql string, mayAsk bool) (any, error) {
	if err := need("sql", sql); err != nil {
		return nil, err
	}
	if len(sql) > MaxSQLBytes {
		return nil, errs.Newf(errs.InvalidArgument, "The SQL is larger than %d MB.", MaxSQLBytes>>20).WithDetail("field: sql")
	}
	if a.Limit < 0 || a.Limit > MaxRows {
		return nil, errs.Newf(errs.InvalidArgument, "The limit must be between 1 and %d.", MaxRows).WithDetail("field: limit")
	}
	timeout := DefaultTimeout
	if a.TimeoutMs != 0 {
		if a.TimeoutMs < 0 || a.TimeoutMs > MaxTimeout.Milliseconds() {
			return nil, errs.Newf(errs.InvalidArgument, "The timeout must be between 1 and %d ms.", MaxTimeout.Milliseconds()).WithDetail("field: timeoutMs")
		}
		timeout = time.Duration(a.TimeoutMs) * time.Millisecond
	}
	c, policy, err := s.allowed(ctx, a.Connection)
	if err != nil {
		return nil, err
	}
	req := query.RunRequest{
		Connection: string(c.ID), Database: a.Database, Schema: a.Schema, SQL: sql,
		Caller: guard.Caller{Type: callerForGuard, Policy: policy}, Limit: a.Limit, Timeout: timeout,
	}

	// Ask the Guard first, without running anything.
	dry := req
	dry.DryRun = true
	judged, err := s.Backend.Run(ctx, dry)
	if err != nil {
		return nil, err
	}
	needsApproval, ask := false, query.StatementResult{}
	for _, st := range judged.Statements {
		if st.Verdict == guard.NeedsApproval && !needsApproval {
			needsApproval, ask = true, st
		}
	}
	if needsApproval {
		if !mayAsk {
			return nil, errs.New(errs.PermissionDenied, "A plan can only be shown for a statement that needs no approval.").
				WithHint("Use run_query for statements that change data.")
		}
		if a.ApprovalID == "" {
			return nil, s.requestApproval(ctx, c, req, ask)
		}
		if err := s.Approvals.Consume(ctx, a.ApprovalID, c.ID, a.Database, a.Schema, sql); err != nil {
			return nil, err
		}
		req.Approved = true
	}

	res, err := s.Backend.Run(ctx, req)
	if err != nil {
		return nil, err
	}
	return shape(res), nil
}

// requestApproval records the pending action and returns NEEDS_APPROVAL with its id.
func (s *service) requestApproval(ctx context.Context, c domain.Connection, req query.RunRequest, st query.StatementResult) error {
	ap, err := s.Approvals.Request(ctx, approvalRequest(c, req, st))
	if err != nil {
		return err
	}
	return withExtra{
		err: errs.New(errs.NeedsApproval, st.Reason).WithRisk(st.Kind.String()).WithNextAction("wait_for_approval").AsRetryable().
			WithHint("Ask the user to approve it with `dbview approvals approve " + ap.ID + "`, then call run_query again with the same SQL and this approvalId."),
		extra: map[string]any{"approvalId": ap.ID, "expiresAt": ap.ExpiresAt},
	}
}

// shape turns the single statement result into the tool output, keeping it under the byte limit.
func shape(res query.RunResult) runOutput {
	st := res.Statements[0]
	out := runOutput{
		Kind: st.Kind.String(), Columns: make([]columnInfo, len(st.Columns)), RowCount: st.RowCount, HasMore: st.HasMore,
		RowsAffected: st.RowsAffected, DurationMs: st.DurationMs, Warnings: res.Warnings, Rows: []domain.Row{},
	}
	for i, c := range st.Columns {
		out.Columns[i] = columnInfo{Name: c.Name, Type: c.TypeName}
	}
	budget := MaxResultBytes
	for _, r := range st.Rows {
		b, err := json.Marshal(r)
		if err != nil || budget-len(b)-1 < 0 {
			out.Truncated, out.HasMore = true, true
			break
		}
		budget -= len(b) + 1
		out.Rows = append(out.Rows, r)
	}
	out.RowCount = len(out.Rows)
	return out
}

func (s *service) capabilities(ctx context.Context, _ json.RawMessage) (any, error) {
	types, err := s.Backend.Types(ctx)
	if err != nil {
		return nil, err
	}
	type typeInfo struct {
		ID      string         `json:"id"`
		Name    string         `json:"name"`
		Dialect domain.Dialect `json:"dialect"`
	}
	infos := make([]typeInfo, len(types))
	for i, t := range types {
		infos[i] = typeInfo{t.ID, t.Name, t.Dialect}
	}
	return map[string]any{
		"name": "dbview", "version": s.Version, "contractVersion": contract.Version,
		"databaseTypes": infos, "tools": ToolNames,
		"limits": map[string]any{
			"maxRows": MaxRows, "maxResultBytes": MaxResultBytes, "maxSqlBytes": MaxSQLBytes,
			"statementsPerCall": 1, "defaultTimeoutMs": DefaultTimeout.Milliseconds(), "maxTimeoutMs": MaxTimeout.Milliseconds(),
		},
		"writes": map[string]any{"default": "blocked", "approvalRequired": true, "approvalMinutes": 5},
	}, nil
}

func approvalRequest(c domain.Connection, req query.RunRequest, st query.StatementResult) approval.NewRequest {
	return approval.NewRequest{
		ConnectionID: c.ID, ConnectionName: c.Name, Database: req.Database, Schema: req.Schema, SQL: req.SQL,
		Kind: st.Kind.String(), Reason: st.Reason, Caller: string(req.Caller.Type),
	}
}
