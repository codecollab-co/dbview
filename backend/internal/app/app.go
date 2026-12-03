// Package app is the composition root: it builds the real services from the
// SQLite store, the keychain and the driver registry. Adapters (CLI, desktop,
// MCP) call Open and use the services; nothing else wires dependencies.
package app

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/approval"
	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/dashboard"
	"github.com/codecollab-co/dbview/core/dataedit"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/er"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/events"
	"github.com/codecollab-co/dbview/core/netproxy"
	"github.com/codecollab-co/dbview/core/query"
	"github.com/codecollab-co/dbview/core/schema"
	"github.com/codecollab-co/dbview/core/settings"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/core/testdata"
	"github.com/codecollab-co/dbview/core/transfer"
	"github.com/codecollab-co/dbview/core/txn"
	"github.com/codecollab-co/dbview/driver"
	"github.com/codecollab-co/dbview/driver/jdbc"
	"github.com/codecollab-co/dbview/driver/mariadb"
	"github.com/codecollab-co/dbview/driver/mysql"
	"github.com/codecollab-co/dbview/driver/pg"
	"github.com/codecollab-co/dbview/driver/sqlite"
	"github.com/codecollab-co/dbview/internal/app/drivercat"
	"github.com/codecollab-co/dbview/secret"
	"github.com/codecollab-co/dbview/store"
	"github.com/codecollab-co/dbview/tunnel"
)

// HomeEnv overrides the data folder, which defaults to ~/.dbview.
const HomeEnv = "DBVIEW_HOME"

// keychainService groups DBView's entries in the system keychain.
const keychainService = "dbview"

// App holds the services and the resources they use.
type App struct {
	Connections *conn.Service
	Schema      *schema.Service
	Query       *query.Service
	// The rest serves the desktop app and the end-to-end adapter (see the api package).
	Home       string
	Bus        *events.Bus
	Secrets    conn.Secrets
	Sessions   *Sessions
	Executions *Executions
	Workspace  *store.Workspace
	Settings   *store.Settings
	Saved      *store.SavedQueries
	// SavedQueries is the saved-query service (names, folders, scopes) over Saved.
	SavedQueries *query.Saved
	History      query.History
	Log          *slog.Logger
	// Agent access: approvals of agent writes, and per-connection agent policy and MCP settings.
	Approvals *approval.Service
	Agent     *store.Agent
	// AI is bring-your-own-model chat and the agent loop.
	AI *ai.Service
	// DataEdit stages and commits row changes. Txn keeps manual transactions open between CLI calls (the runtime
	// serves it); console sessions of the app keep their own (see txn.go).
	DataEdit *dataedit.Service
	Txn      *txn.Manager
	// Tasks runs background work (import, export, run-file); Transfer starts those tasks.
	Tasks    *task.Engine
	Transfer *transfer.Service
	// TestData fills a table with generated rows, as a task.
	TestData *testdata.Service
	// Drivers lists the databases DBView knows and manages the JDBC driver jars.
	Drivers *drivercat.Service
	// Proxy holds the network proxy setting (the password is in the keychain). Driver downloads and the AI providers follow it.
	Proxy *netproxy.Service
	// ER builds ER diagram models and keeps saved diagrams.
	ER *er.Service
	// Dashboards keeps charts and dashboards and runs charts (always as a read, through the Guard).
	Dashboards *dashboard.Service
	db         *store.DB

	hostKeys     *hostKeys
	approvalPoll time.Duration
	stopWatch    context.CancelFunc // set by StartApprovalWatch
}

// Home returns the data folder.
func Home() (string, error) {
	if h := os.Getenv(HomeEnv); h != "" {
		return h, nil
	}
	u, err := os.UserHomeDir()
	if err != nil {
		return "", errs.Wrap(errs.Internal, "Could not find your home folder.", err).
			WithHint("Set " + HomeEnv + " to a folder DBView may use.")
	}
	return filepath.Join(u, ".dbview"), nil
}

// Registry returns the registry of supported database types.
func Registry() *driver.Registry {
	r := driver.NewRegistry()
	r.Register(pg.Type, pg.Driver{})
	r.Register(mysql.Type, mysql.Driver{})
	r.Register(mariadb.Type, mariadb.Driver{})
	r.Register(sqlite.Type, sqlite.Driver{})
	jdbc.Default.Register(r, jdbc.SQLServer)
	jdbc.Default.Register(r, jdbc.Oracle)
	return r
}

// Options configures OpenWith. The zero value is what the desktop app uses.
type Options struct {
	Home    string
	Secrets conn.Secrets // nil means the system keychain
	Log     *slog.Logger // nil means discard
	Limits  *Limits      // nil means DefaultLimits
	// TunnelPoll and ApprovalPoll are how often tunnel.state and approval.* are checked (default 1 s). Tests shorten them.
	TunnelPoll, ApprovalPoll time.Duration
	// Tasks sets the task engine's timings (heartbeat, how long a silent task counts as dead). Tests shorten them.
	Tasks task.Options
	// Drivers is the JDBC bridge whose driver jars the app manages; nil means jdbc.Default. Tests give one with a folder of its own.
	Drivers *jdbc.Bridge
}

// Open opens the app database in home and builds the services.
func Open(ctx context.Context, home string) (*App, error) {
	return OpenWith(ctx, Options{Home: home})
}

// OpenWith is Open with options.
func OpenWith(ctx context.Context, o Options) (*App, error) {
	db, err := store.Open(ctx, filepath.Join(o.Home, "app.db"))
	if err != nil {
		return nil, err
	}
	ids := domain.UUIDv7{}
	secrets := o.Secrets
	if secrets == nil {
		secrets = secret.NewKeychain(keychainService)
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	lim := DefaultLimits()
	if o.Limits != nil {
		lim = *o.Limits
	}
	bus := events.NewBus(1024)
	connections := conn.New(db.Connections(), secrets, Registry(), ids, time.Now).WithGroups(db.Groups())
	// SSH, cloud tunnels and tokens. An unknown SSH server is refused with NextAction trust_host_key
	// until ConnectionService.TrustHostKey records the fingerprint the user was shown.
	keys := &hostKeys{}
	poll := o.TunnelPoll
	if poll <= 0 {
		poll = time.Second
	}
	connections.WithCloudAccess(watchedAccess{
		Access: tunnel.Access{KnownHosts: filepath.Join(o.Home, "known_hosts"), Trust: keys.trust}, bus: bus, poll: poll,
	})
	sessions := newSessions(connections, bus, ids, time.Now, log)
	idle := func(ctx context.Context) time.Duration { // the setting txn.idleTimeout; a damaged value falls back to the default
		d, err := settings.New(db.Settings(), time.Now).Duration(ctx, "txn.idleTimeout")
		if err != nil {
			return txn.DefaultIdleTimeout
		}
		return d
	}
	sessions.idle = idle
	approvals := approval.New(db.Approvals(), ids, time.Now)
	// The proxy password lives in the shared keychain, so its reference carries this data folder's id.
	install, fresh, err := installID(o.Home, ids)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	proxy := netproxy.New(settings.New(db.Settings(), time.Now), secrets, time.Now).WithScope(install)
	if fresh { // a folder that predates the scoped reference keeps its password
		if err := proxy.AdoptLegacyPassword(ctx); err != nil {
			log.Warn("the proxy password of an older version could not be moved", "error", err)
		}
	}
	app := &App{
		Connections: connections,
		Schema:      schema.New(connections),
		Query:       query.New(connections, db.History(), ids, time.Now),
		Home:        o.Home, Bus: bus, Secrets: secrets, Sessions: sessions,
		Executions: newExecutions(connections, sessions, db.History(), bus, ids, time.Now, log, lim),
		Workspace:  db.Workspace(), Settings: db.Settings(), Saved: db.SavedQueries(), History: db.History(), Log: log,
		SavedQueries: query.NewSaved(connections, db.SavedQueries(), ids, time.Now),
		Approvals:    approvals, Agent: db.Agent(),
		AI:       newAI(connections, secrets, db, approvals, ids, netproxy.Func(proxy.Source)),
		Proxy:    proxy,
		DataEdit: dataedit.New(connections, db.History(), ids, time.Now),
		Txn:      txn.NewManager(connections, db.History(), ids, time.Now, idle),
		ER:       er.New(connections, db.ERDiagrams(), ids, time.Now),
		db:       db, hostKeys: keys, approvalPoll: o.ApprovalPoll,
	}
	app.initTransfer(db, ids, o.Tasks)
	bridge := o.Drivers
	if bridge == nil {
		bridge = jdbc.Default
	}
	bridge.SetHTTPClient(netproxy.NewClient(proxy.Source)) // driver downloads follow the proxy setting
	app.Drivers = drivercat.New(bridge, app.Tasks, jdbc.Specs())
	app.Dashboards = newDashboards(connections, db, app.AI, ids)
	return app, nil
}

// Shutdown cancels every execution and closes every session. It is safe to call twice.
func (a *App) Shutdown() {
	a.quitTasks()
	if a.stopWatch != nil {
		a.stopWatch()
	}
	a.Executions.Shutdown()
	a.Sessions.CloseAll()
	for _, w := range a.Txn.CloseAll(context.Background()) {
		a.Log.Warn("rolled back an open transaction", "detail", w)
	}
}

// Reset removes everything the user created: connections (and their passwords), history,
// settings (and the proxy password), the workspace, AI providers (and their keys), presets and chats, and approvals. It exists for the end-to-end adapter.
func (a *App) Reset(ctx context.Context) error {
	if err := a.Tasks.CancelAll(ctx); err != nil {
		return err
	}
	a.Executions.Shutdown()
	list, err := a.Connections.List(ctx)
	if err != nil {
		return err
	}
	for _, c := range list {
		a.Sessions.CloseConnection(c.ID)
		if err := a.Connections.Delete(ctx, c.ID); err != nil {
			return err
		}
	}
	if err := a.Dashboards.Reset(ctx); err != nil {
		return err
	}
	if err := a.resetAI(ctx); err != nil {
		return err
	}
	if err := a.Proxy.ClearPassword(); err != nil {
		return err
	}
	return a.db.ResetAll(ctx)
}

// resetAI deletes providers (and their keys), presets and chats through the AI service.
func (a *App) resetAI(ctx context.Context) error {
	providers, err := a.AI.ListProviders(ctx)
	if err != nil {
		return err
	}
	for _, p := range providers {
		if err := a.AI.DeleteProvider(ctx, p.ID); err != nil {
			return err
		}
	}
	presets, err := a.AI.ListPresets(ctx)
	if err != nil {
		return err
	}
	for _, p := range presets {
		if err := a.AI.DeletePreset(ctx, p.ID); err != nil {
			return err
		}
	}
	for {
		chats, err := a.AI.ListChats(ctx, 1000)
		if err != nil || len(chats) == 0 {
			return err
		}
		for _, c := range chats {
			if err := a.AI.DeleteChat(ctx, c.ID); err != nil {
				return err
			}
		}
	}
}

// Close shuts down and releases the database.
func (a *App) Close() error {
	a.Shutdown()
	return a.db.Close()
}

// StartHeartbeat publishes system.heartbeat every second until ctx ends. The UI uses it
// to show that events arrive, and the window check to prove the event path.
func (a *App) StartHeartbeat(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for seq := 1; ; seq++ {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				a.Bus.Publish(HeartbeatEvent{Seq: seq, Time: now.UTC()})
			}
		}
	}()
}

// installID returns the id kept in the data folder (made on first use); fresh is true when it was just made.
func installID(home string, ids domain.IDGenerator) (id string, fresh bool, err error) {
	path := filepath.Join(home, "install-id")
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) > 0 { //nolint:gosec // a fixed name in the data folder
		return strings.TrimSpace(string(b)), false, nil
	}
	id = ids.New()
	if err := os.WriteFile(path, []byte(id+"\n"), 0o600); err != nil {
		return "", false, errs.Wrap(errs.Internal, "The data folder cannot be written.", err).WithDetail(path)
	}
	return id, true, nil
}
