package api

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/internal/app"
)

// ConnectionService manages saved connections and the sessions opened on them.
type ConnectionService struct{ a *app.App }

// ConnectionInput is what the connection form sends. An empty ID creates a connection.
type ConnectionInput struct {
	ID          domain.ConnectionID `json:"id,omitempty"`
	Name        string              `json:"name"`
	TypeID      string              `json:"typeId"`
	Color       string              `json:"color,omitempty"`
	Environment string              `json:"environment,omitempty"`
	Mode        domain.AccessMode   `json:"mode,omitempty"`
	Host        string              `json:"host,omitempty"`
	Port        int                 `json:"port,omitempty"`
	Database    string              `json:"database,omitempty"`
	User        string              `json:"user,omitempty"`
	Options     map[string]string   `json:"options,omitempty"`
	TLS         domain.TLSMode      `json:"tls,omitempty"`
	// GroupID puts a new connection into a group. It is ignored for an update: use MoveItems.
	GroupID domain.GroupID `json:"groupId,omitempty"`
}

func (in ConnectionInput) toDomain() domain.Connection {
	return domain.Connection{ID: in.ID, Name: in.Name, TypeID: in.TypeID, Color: in.Color, Environment: in.Environment,
		Mode: in.Mode, Host: in.Host, Port: in.Port, Database: in.Database, User: in.User, Options: in.Options, TLS: in.TLS}
}

// ConnectionView is a saved connection as the UI sees it: no secret, only whether one is stored.
type ConnectionView struct {
	ID          domain.ConnectionID `json:"id"`
	Name        string              `json:"name"`
	TypeID      string              `json:"typeId"`
	Color       string              `json:"color"`
	Environment string              `json:"environment"`
	Mode        domain.AccessMode   `json:"mode"`
	Host        string              `json:"host"`
	Port        int                 `json:"port"`
	Database    string              `json:"database"`
	User        string              `json:"user"`
	Options     map[string]string   `json:"options"`
	TLS         domain.TLSMode      `json:"tls"`
	HasSecret   bool                `json:"hasSecret"`
	State       string              `json:"state"` // closed or open
	GroupID     domain.GroupID      `json:"groupId,omitempty"`
	Position    int                 `json:"position"`
	CreatedAt   time.Time           `json:"createdAt"`
	UpdatedAt   time.Time           `json:"updatedAt"`
}

func (s *ConnectionService) view(c domain.Connection) ConnectionView {
	state := "closed"
	if s.a.Sessions.IsOpen(c.ID) {
		state = "open"
	}
	opts := c.Options
	if opts == nil {
		opts = map[string]string{}
	}
	return ConnectionView{ID: c.ID, Name: c.Name, TypeID: c.TypeID, Color: c.Color, Environment: c.Environment, Mode: c.Mode,
		Host: c.Host, Port: c.Port, Database: c.Database, User: c.User, Options: opts, TLS: c.TLS,
		HasSecret: c.HasPassword(), State: state, GroupID: c.GroupID, Position: c.Position, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}
}

// ListConnectionsResponse lists connections in tree order (position, then name).
type ListConnectionsResponse struct {
	Items []ConnectionView `json:"items"`
}

// ListConnections returns every saved connection.
func (s *ConnectionService) ListConnections(ctx context.Context, _ Empty) (ListConnectionsResponse, error) {
	return do(ctx, s.a, "ConnectionService.ListConnections", func(ctx context.Context) (ListConnectionsResponse, error) {
		list, err := s.a.Connections.List(ctx)
		out := make([]ConnectionView, len(list))
		for i, c := range list {
			out[i] = s.view(c)
		}
		return ListConnectionsResponse{Items: out}, err
	})
}

// IDRequest is a request that names one connection.
type IDRequest struct {
	ID domain.ConnectionID `json:"id"`
}

// GetConnection returns one connection.
func (s *ConnectionService) GetConnection(ctx context.Context, req IDRequest) (ConnectionView, error) {
	return do(ctx, s.a, "ConnectionService.GetConnection", func(ctx context.Context) (ConnectionView, error) {
		c, err := s.a.Connections.Get(ctx, req.ID)
		return s.view(c), err
	})
}

// SaveConnectionRequest creates or updates a connection. Secret absent keeps the stored password.
type SaveConnectionRequest struct {
	Connection  ConnectionInput `json:"connection"`
	Secret      *string         `json:"secret,omitempty"`
	ClearSecret bool            `json:"clearSecret,omitempty"`
	UpdatedAt   *time.Time      `json:"updatedAt,omitempty"`
}

// SaveConnection creates or updates a connection.
func (s *ConnectionService) SaveConnection(ctx context.Context, req SaveConnectionRequest) (ConnectionView, error) {
	return do(ctx, s.a, "ConnectionService.SaveConnection", func(ctx context.Context) (ConnectionView, error) {
		in := conn.SaveInput{Connection: req.Connection.toDomain(), ExpectedUpdatedAt: req.UpdatedAt}
		switch {
		case req.ClearSecret:
			empty := domain.Secret("")
			in.Password = &empty
		case req.Secret != nil && *req.Secret != "":
			p := domain.Secret(*req.Secret)
			in.Password = &p
		}
		var before domain.Connection
		if in.Connection.ID != "" {
			before, _ = s.a.Connections.Get(ctx, in.Connection.ID) // an unknown id fails in Save below
		}
		newInGroup := in.Connection.ID == "" && req.Connection.GroupID != ""
		if newInGroup { // fail before anything is saved
			if _, err := s.a.Connections.ResolveGroup(ctx, string(req.Connection.GroupID)); err != nil {
				return ConnectionView{}, err
			}
		}
		c, err := s.a.Connections.Save(ctx, in)
		if err == nil && newInGroup {
			if err = s.a.Connections.MoveItems(ctx, conn.MoveRequest{IDs: []string{string(c.ID)}, GroupID: req.Connection.GroupID}); err == nil {
				c.GroupID = req.Connection.GroupID
			}
		}
		if err == nil && before.ID != "" && conn.SessionsStale(before, c, in.Password != nil) {
			s.closeConnection(c.ID) // an open session keeps the old mode, target and password
		}
		return s.view(c), err
	})
}

// DeleteConnection removes a connection, its sessions and its stored password.
func (s *ConnectionService) DeleteConnection(ctx context.Context, req IDRequest) (Empty, error) {
	return do(ctx, s.a, "ConnectionService.DeleteConnection", func(ctx context.Context) (Empty, error) {
		if _, err := s.a.Connections.Get(ctx, req.ID); err != nil {
			return Empty{}, err
		}
		s.closeConnection(req.ID)
		return Empty{}, s.a.Connections.Delete(ctx, req.ID)
	})
}

// TestConnectionRequest tests a connection form without saving it.
type TestConnectionRequest struct {
	Connection ConnectionInput `json:"connection"`
	Secret     *string         `json:"secret,omitempty"`
	// TunnelSecret is the SSH password or key passphrase typed in the form and not saved. Without it the
	// saved one is used, unless the tunnel settings changed (then it must be typed again).
	TunnelSecret *string `json:"tunnelSecret,omitempty"`
}

// TestConnectionResponse is a normal answer even when the test fails.
type TestConnectionResponse struct {
	OK     bool               `json:"ok"`
	Steps  []conn.TestStep    `json:"steps"`
	Server *driver.ServerInfo `json:"server,omitempty"`
	Error  *app.ErrorBody     `json:"error,omitempty"`
}

// TestConnection connects with the given settings and reports each step; no session stays open.
func (s *ConnectionService) TestConnection(ctx context.Context, req TestConnectionRequest) (TestConnectionResponse, error) {
	return do(ctx, s.a, "ConnectionService.TestConnection", func(ctx context.Context) (TestConnectionResponse, error) {
		c := req.Connection.toDomain()
		var typ *driver.DatabaseType
		for _, t := range s.a.Connections.Types() {
			if t.ID == c.TypeID {
				typ = &t
				break
			}
		}
		if typ == nil {
			return TestConnectionResponse{}, errs.Newf(errs.InvalidArgument, "Unknown database type %q.", c.TypeID).WithDetail("field: typeId")
		}
		if typ.FileBased && c.Database != "" {
			if abs, err := filepath.Abs(c.Database); err == nil {
				c.Database = abs
			}
		}
		if c.Port == 0 && !typ.FileBased {
			c.Port = typ.DefaultPort
		}
		if c.TLS == "" {
			c.TLS = domain.TLSPrefer
		}
		if c.Mode == "" {
			c.Mode = domain.ModeReadOnly
		}
		c.SecretRef = ""
		typedTunnel := req.TunnelSecret != nil && *req.TunnelSecret != ""
		if typedTunnel {
			ctx = conn.WithTunnelSecret(ctx, domain.Secret(*req.TunnelSecret))
		}
		if c.ID != "" { // keep the stored password unless a new one is typed
			stored, err := s.a.Connections.Get(ctx, c.ID)
			if err != nil {
				return TestConnectionResponse{}, err
			}
			c.SecretRef = stored.SecretRef
			if req.Secret == nil || *req.Secret == "" {
				if err := conn.CheckSecretTarget(stored, c); err != nil {
					return TestConnectionResponse{}, err
				}
			}
			if !typedTunnel {
				if err := s.a.Connections.CheckTunnelTarget(stored, c); err != nil {
					return TestConnectionResponse{}, err
				}
			}
		}
		if req.Secret != nil && *req.Secret != "" {
			ref := "test/" + (domain.UUIDv7{}).New()
			if err := s.a.Secrets.Set(ref, domain.Secret(*req.Secret)); err != nil {
				return TestConnectionResponse{}, errs.Wrap(errs.SecretUnavailable, "Could not hold the password for the test.", err)
			}
			defer func() { _ = s.a.Secrets.Delete(ref) }()
			c.SecretRef = ref
		}
		rep := s.a.Connections.Test(ctx, c)
		out := TestConnectionResponse{OK: rep.OK, Steps: nonNil(rep.Steps), Server: rep.Server}
		if rep.Failure != nil {
			b := app.ToErrorBody(rep.Failure, "")
			out.Error = &b
		}
		return out, nil
	})
}

// ConnectionInfo describes an open connection.
type ConnectionInfo struct {
	ConnectionID  domain.ConnectionID `json:"connectionId"`
	State         string              `json:"state"`
	Product       string              `json:"product"`
	ServerVersion string              `json:"serverVersion"`
	SessionID     domain.SessionID    `json:"sessionId"`
}

func (s *ConnectionService) emit(id domain.ConnectionID, state, msg string) {
	s.a.Bus.Publish(app.ConnectionStateEvent{ConnectionID: id, State: state, Message: msg})
}

// OpenConnection opens the connection's metadata session (idempotent).
func (s *ConnectionService) OpenConnection(ctx context.Context, req IDRequest) (ConnectionInfo, error) {
	return do(ctx, s.a, "ConnectionService.OpenConnection", func(ctx context.Context) (ConnectionInfo, error) {
		return s.open(ctx, req.ID)
	})
}

func (s *ConnectionService) open(ctx context.Context, id domain.ConnectionID) (ConnectionInfo, error) {
	if _, err := s.a.Connections.Get(ctx, id); err != nil {
		return ConnectionInfo{}, err
	}
	s.emit(id, "opening", "")
	sess, created, err := s.a.Sessions.Meta(ctx, id)
	if err != nil {
		s.emit(id, "failed", errs.From(err).Message)
		return ConnectionInfo{}, err
	}
	if created {
		s.emit(id, "open", "")
	}
	si := sess.Info()
	return ConnectionInfo{ConnectionID: id, State: "open", Product: si.Product, ServerVersion: si.ServerVersion, SessionID: si.SessionID}, nil
}

func (s *ConnectionService) closeConnection(id domain.ConnectionID) {
	was := s.a.Sessions.IsOpen(id)
	s.a.Sessions.CloseConnection(id)
	if was {
		s.emit(id, "closed", "")
	}
}

// CloseConnection closes the metadata session and every console session of the connection.
func (s *ConnectionService) CloseConnection(ctx context.Context, req IDRequest) (Empty, error) {
	return do(ctx, s.a, "ConnectionService.CloseConnection", func(context.Context) (Empty, error) {
		s.closeConnection(req.ID)
		return Empty{}, nil
	})
}

// OpenSessionRequest opens a console session.
type OpenSessionRequest struct {
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Catalog      string              `json:"catalog,omitempty"`
	Schema       string              `json:"schema,omitempty"`
}

// OpenSession opens a session bound to one database, for one SQL console.
func (s *ConnectionService) OpenSession(ctx context.Context, req OpenSessionRequest) (app.SessionInfo, error) {
	return do(ctx, s.a, "ConnectionService.OpenSession", func(ctx context.Context) (app.SessionInfo, error) {
		sess, err := s.a.Sessions.Open(ctx, req.ConnectionID, req.Catalog, req.Schema)
		if err != nil {
			return app.SessionInfo{}, err
		}
		return sess.Info(), nil
	})
}

// SessionRequest names one session.
type SessionRequest struct {
	SessionID domain.SessionID `json:"sessionId"`
}

// CloseSession cancels the session's executions and closes it.
func (s *ConnectionService) CloseSession(ctx context.Context, req SessionRequest) (Empty, error) {
	return do(ctx, s.a, "ConnectionService.CloseSession", func(context.Context) (Empty, error) {
		return Empty{}, s.a.Sessions.Close(req.SessionID)
	})
}

// SetSessionScopeRequest moves a session to another database or schema.
type SetSessionScopeRequest struct {
	SessionID domain.SessionID `json:"sessionId"`
	Catalog   string           `json:"catalog,omitempty"`
	Schema    string           `json:"schema,omitempty"`
}

// SetSessionScope is like USE: the session id stays, the database changes.
func (s *ConnectionService) SetSessionScope(ctx context.Context, req SetSessionScopeRequest) (app.SessionInfo, error) {
	return do(ctx, s.a, "ConnectionService.SetSessionScope", func(ctx context.Context) (app.SessionInfo, error) {
		return s.a.Sessions.SetScope(ctx, req.SessionID, req.Catalog, req.Schema)
	})
}

// ListDatabaseTypesResponse lists what the New Connection form offers.
type ListDatabaseTypesResponse struct {
	Items []driver.DatabaseType `json:"items"`
}

// ListDatabaseTypes returns the supported database types.
func (s *ConnectionService) ListDatabaseTypes(ctx context.Context, _ Empty) (ListDatabaseTypesResponse, error) {
	return do(ctx, s.a, "ConnectionService.ListDatabaseTypes", func(context.Context) (ListDatabaseTypesResponse, error) {
		return ListDatabaseTypesResponse{Items: nonNil(s.a.Connections.Types())}, nil
	})
}

// TrustHostKeyRequest records that the user checked the fingerprint of an SSH server. Host and
// Fingerprint come from the error of the failed open or test (NextAction trust_host_key): its Detail is
// "<host:port> <key type> <fingerprint>". When ConnectionID is set the connection is opened again; without
// it the agreement waits two minutes for the caller's next attempt (for example the form's test).
type TrustHostKeyRequest struct {
	ConnectionID domain.ConnectionID `json:"connectionId,omitempty"`
	Host         string              `json:"host"`
	Fingerprint  string              `json:"fingerprint"`
}

// TrustHostKeyResponse echoes what was trusted and, when the connection was retried, how it opened.
type TrustHostKeyResponse struct {
	Host        string          `json:"host"`
	Fingerprint string          `json:"fingerprint"`
	Connection  *ConnectionInfo `json:"connection,omitempty"`
}

// TrustHostKey trusts exactly the fingerprint the user was shown, once, and retries the connection. A
// server that presents another key is refused again, so a swapped key cannot ride on an earlier answer.
func (s *ConnectionService) TrustHostKey(ctx context.Context, req TrustHostKeyRequest) (TrustHostKeyResponse, error) {
	return do(ctx, s.a, "ConnectionService.TrustHostKey", func(ctx context.Context) (TrustHostKeyResponse, error) {
		if req.Host == "" || !strings.HasPrefix(req.Fingerprint, "SHA256:") {
			return TrustHostKeyResponse{}, errs.New(errs.InvalidArgument, "Give the host and the SHA256 fingerprint that was shown.").
				WithDetail("field: host, fingerprint")
		}
		out := TrustHostKeyResponse{Host: req.Host, Fingerprint: req.Fingerprint}
		if req.ConnectionID != "" {
			if _, err := s.a.Connections.Get(ctx, req.ConnectionID); err != nil {
				return out, err
			}
		}
		s.a.AllowHostKey(req.Host, req.Fingerprint)
		if req.ConnectionID == "" { // the caller retries its own test or open; the agreement waits for it
			return out, nil
		}
		defer s.a.ForgetHostKey(req.Host)
		info, err := s.open(ctx, req.ConnectionID)
		if err != nil {
			return out, err
		}
		out.Connection = &info
		return out, nil
	})
}

// SetTunnelSecretRequest stores the SSH password or key passphrase of a connection. Secret is write-only;
// an empty one removes the stored secret.
type SetTunnelSecretRequest struct {
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Secret       string              `json:"secret"`
}

// SetTunnelSecret stores or removes the tunnel password of a connection.
func (s *ConnectionService) SetTunnelSecret(ctx context.Context, req SetTunnelSecretRequest) (Empty, error) {
	return do(ctx, s.a, "ConnectionService.SetTunnelSecret", func(ctx context.Context) (Empty, error) {
		return Empty{}, s.a.Connections.SetTunnelSecret(ctx, req.ConnectionID, domain.Secret(req.Secret))
	})
}

// AgentPolicyRequest names a connection.
type AgentPolicyRequest struct {
	ConnectionID domain.ConnectionID `json:"connectionId"`
}

// AgentPolicyResponse is what AI agent mode and MCP clients may do on a connection.
type AgentPolicyResponse struct {
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Policy       guard.AgentPolicy   `json:"policy"` // none (default), read or write-with-approval
}

// GetAgentPolicy returns the agent policy of a connection (NOT_FOUND for an unknown id).
func (s *ConnectionService) GetAgentPolicy(ctx context.Context, req AgentPolicyRequest) (AgentPolicyResponse, error) {
	return do(ctx, s.a, "ConnectionService.GetAgentPolicy", func(ctx context.Context) (AgentPolicyResponse, error) {
		p, err := s.a.Agent.Policy(ctx, req.ConnectionID)
		return AgentPolicyResponse{ConnectionID: req.ConnectionID, Policy: p}, err
	})
}

// SetAgentPolicyRequest changes the policy. It is the only thing this call does.
type SetAgentPolicyRequest struct {
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Policy       guard.AgentPolicy   `json:"policy"`
}

// SetAgentPolicy sets what agents may do on a connection. Even write-with-approval approves nothing: every
// write still waits in ApprovalService. An unknown value is INVALID_ARGUMENT.
func (s *ConnectionService) SetAgentPolicy(ctx context.Context, req SetAgentPolicyRequest) (AgentPolicyResponse, error) {
	return do(ctx, s.a, "ConnectionService.SetAgentPolicy", func(ctx context.Context) (AgentPolicyResponse, error) {
		if err := s.a.Agent.SetPolicy(ctx, req.ConnectionID, req.Policy); err != nil {
			return AgentPolicyResponse{}, err
		}
		return AgentPolicyResponse(req), nil
	})
}

// GroupView is a group of the tree.
type GroupView struct {
	ID          domain.GroupID `json:"id"`
	Name        string         `json:"name"`
	Color       string         `json:"color"`
	Collapsed   bool           `json:"collapsed"`
	Position    int            `json:"position"`
	Connections int            `json:"connections"` // how many connections the group holds
}

// ListGroupsResponse lists the groups in tree order.
type ListGroupsResponse struct {
	Items []GroupView `json:"items"`
}

func (s *ConnectionService) groupViews(ctx context.Context) ([]GroupView, error) {
	groups, err := s.a.Connections.ListGroups(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.a.Connections.List(ctx)
	if err != nil {
		return nil, err
	}
	counts := map[domain.GroupID]int{}
	for _, c := range list {
		counts[c.GroupID]++
	}
	out := make([]GroupView, len(groups))
	for i, g := range groups {
		out[i] = GroupView{ID: g.ID, Name: g.Name, Color: g.Color, Collapsed: g.Collapsed, Position: g.Position, Connections: counts[g.ID]}
	}
	return out, nil
}

// ListGroups returns the connection groups.
func (s *ConnectionService) ListGroups(ctx context.Context, _ Empty) (ListGroupsResponse, error) {
	return do(ctx, s.a, "ConnectionService.ListGroups", func(ctx context.Context) (ListGroupsResponse, error) {
		out, err := s.groupViews(ctx)
		return ListGroupsResponse{Items: nonNil(out)}, err
	})
}

// SaveGroupRequest creates a group (no id) or changes the name, colour and folded state of one.
type SaveGroupRequest struct {
	ID        domain.GroupID `json:"id,omitempty"`
	Name      string         `json:"name"`
	Color     string         `json:"color,omitempty"`
	Collapsed bool           `json:"collapsed,omitempty"`
}

// SaveGroup creates or updates a group.
func (s *ConnectionService) SaveGroup(ctx context.Context, req SaveGroupRequest) (GroupView, error) {
	return do(ctx, s.a, "ConnectionService.SaveGroup", func(ctx context.Context) (GroupView, error) {
		g, err := s.a.Connections.SaveGroup(ctx, conn.GroupInput{ID: req.ID, Name: req.Name, Color: req.Color, Collapsed: req.Collapsed})
		return s.groupView(ctx, g, err)
	})
}

func (s *ConnectionService) groupView(ctx context.Context, g domain.Group, err error) (GroupView, error) {
	if err != nil {
		return GroupView{}, err
	}
	views, err := s.groupViews(ctx)
	for _, v := range views {
		if v.ID == g.ID {
			return v, err
		}
	}
	return GroupView{}, err
}

// GroupRequest names one group.
type GroupRequest struct {
	ID domain.GroupID `json:"id"`
}

// DeleteGroup removes a group; its connections stay and become ungrouped.
func (s *ConnectionService) DeleteGroup(ctx context.Context, req GroupRequest) (Empty, error) {
	return do(ctx, s.a, "ConnectionService.DeleteGroup", func(ctx context.Context) (Empty, error) {
		return Empty{}, s.a.Connections.DeleteGroup(ctx, req.ID)
	})
}

// SetGroupCollapsedRequest folds or unfolds a group in the tree.
type SetGroupCollapsedRequest struct {
	ID        domain.GroupID `json:"id"`
	Collapsed bool           `json:"collapsed"`
}

// SetGroupCollapsed remembers whether the tree shows a group folded; it survives a restart.
func (s *ConnectionService) SetGroupCollapsed(ctx context.Context, req SetGroupCollapsedRequest) (GroupView, error) {
	return do(ctx, s.a, "ConnectionService.SetGroupCollapsed", func(ctx context.Context) (GroupView, error) {
		g, err := s.a.Connections.SetGroupCollapsed(ctx, req.ID, req.Collapsed)
		return s.groupView(ctx, g, err)
	})
}

// MoveItemsRequest regroups and reorders. IDs are connections (put into GroupID, empty for none) or groups
// (reordered only). BeforeID is the item to put them before, or empty for the end.
type MoveItemsRequest struct {
	IDs      []string       `json:"ids"`
	GroupID  domain.GroupID `json:"groupId,omitempty"`
	BeforeID string         `json:"beforeId,omitempty"`
}

// MoveItems moves connections between groups and orders connections or groups. The order is stored.
func (s *ConnectionService) MoveItems(ctx context.Context, req MoveItemsRequest) (Empty, error) {
	return do(ctx, s.a, "ConnectionService.MoveItems", func(ctx context.Context) (Empty, error) {
		return Empty{}, s.a.Connections.MoveItems(ctx, conn.MoveRequest{IDs: req.IDs, GroupID: req.GroupID, BeforeID: req.BeforeID})
	})
}

// SetConnectionColorRequest changes only the colour.
type SetConnectionColorRequest struct {
	ID    domain.ConnectionID `json:"id"`
	Color string              `json:"color"`
}

// SetConnectionColor changes the colour of a connection (a swatch name or #rrggbb).
func (s *ConnectionService) SetConnectionColor(ctx context.Context, req SetConnectionColorRequest) (ConnectionView, error) {
	return do(ctx, s.a, "ConnectionService.SetConnectionColor", func(ctx context.Context) (ConnectionView, error) {
		c, err := s.a.Connections.SetColor(ctx, req.ID, req.Color)
		return s.view(c), err
	})
}

// DuplicateConnectionRequest copies a saved connection. An empty name becomes "Copy of <name>".
type DuplicateConnectionRequest struct {
	ID   domain.ConnectionID `json:"id"`
	Name string              `json:"name,omitempty"`
}

// DuplicateConnection copies a connection with its password and tunnel password, into the same group.
func (s *ConnectionService) DuplicateConnection(ctx context.Context, req DuplicateConnectionRequest) (ConnectionView, error) {
	return do(ctx, s.a, "ConnectionService.DuplicateConnection", func(ctx context.Context) (ConnectionView, error) {
		c, err := s.a.Connections.Duplicate(ctx, req.ID, req.Name)
		return s.view(c), err
	})
}
