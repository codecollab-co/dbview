package app

import (
	"context"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/events"
	"github.com/codecollab-co/dbview/tunnel"
)

// EventTunnelState reports the health of a connection's tunnel.
const EventTunnelState = "tunnel.state"

// TunnelStateEvent is sent when a tunnel comes up and whenever its state, message or restart count changes.
type TunnelStateEvent struct {
	ConnectionID domain.ConnectionID `json:"connectionId"`
	Kind         string              `json:"kind"`  // ssh, aws-ssm, azure-bastion, gcp-iap, gcp-cloudsql or oci-bastion
	State        string              `json:"state"` // up, degraded, failed or closed
	Message      string              `json:"message,omitempty"`
	Restarts     int                 `json:"restarts"`
}

// EventName implements events.Event.
func (TunnelStateEvent) EventName() string { return EventTunnelState }

// hostKeyAgreementTTL is how long an agreement to trust a key waits for the connection attempt that uses it.
const hostKeyAgreementTTL = 2 * time.Minute

// hostKeys holds the keys the user has just agreed to trust. An entry is used once: the key
// then lives in known_hosts. A server that shows another key than the one agreed is refused.
type hostKeys struct {
	mu      sync.Mutex
	allowed map[string]agreement // host:port as dialled
}

type agreement struct {
	fingerprint string
	until       time.Time
}

// AllowHostKey records that the user agreed to trust the SSH server host (host:port as dialled) showing fingerprint.
func (a *App) AllowHostKey(host, fingerprint string) { a.hostKeys.allow(host, fingerprint) }

// ForgetHostKey drops an agreement that was not used.
func (a *App) ForgetHostKey(host string) { a.hostKeys.forget(host) }

func (h *hostKeys) forget(host string) {
	h.mu.Lock()
	delete(h.allowed, host)
	h.mu.Unlock()
}

func (h *hostKeys) allow(host, fingerprint string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.allowed == nil {
		h.allowed = map[string]agreement{}
	}
	h.allowed[host] = agreement{fingerprint, time.Now().Add(hostKeyAgreementTTL)}
}

// trust is tunnel.Access.Trust. Without a prior agreement it refuses like the default does
// (NextAction trust_host_key), so the UI can show the fingerprint and ask.
func (h *hostKeys) trust(_ context.Context, k tunnel.HostKey) (bool, error) {
	h.mu.Lock()
	want, ok := h.allowed[k.Host]
	delete(h.allowed, k.Host)
	h.mu.Unlock()
	ok = ok && time.Now().Before(want.until)
	switch {
	case ok && want.fingerprint == k.Fingerprint:
		return true, nil
	case ok:
		return false, errs.New(errs.TunnelFailed, "The SSH server's key is not the one you agreed to trust. DBView did not connect.").
			WithDetail(k.Host + " " + k.Type + " " + k.Fingerprint).WithNextAction("trust_host_key").
			WithHint("Check the new fingerprint with the server's owner before trusting it.")
	}
	return false, errs.New(errs.TunnelFailed, "DBView has not seen this SSH server before.").
		WithDetail(k.Host + " " + k.Type + " " + k.Fingerprint).WithNextAction("trust_host_key").
		WithHint("Check that the fingerprint matches the server's, then trust it to continue.")
}

type connKey struct{}

// withConnection tells the tunnel layer which saved connection a session is opened for.
func withConnection(ctx context.Context, id domain.ConnectionID) context.Context {
	return context.WithValue(ctx, connKey{}, id)
}

// watchedAccess is the app's conn.CloudAccess: tunnel.Access plus a watcher that publishes
// tunnel.state for every tunnel it opens.
type watchedAccess struct {
	tunnel.Access
	bus  *events.Bus
	poll time.Duration
}

var _ conn.CloudAccess = watchedAccess{}

// OpenTunnel implements conn.CloudAccess.
func (w watchedAccess) OpenTunnel(ctx context.Context, req conn.TunnelRequest, report func(conn.TestStep)) (conn.Tunnel, error) {
	t, err := w.Access.OpenTunnel(ctx, req, report)
	if err != nil {
		return nil, err
	}
	id, _ := ctx.Value(connKey{}).(domain.ConnectionID)
	h, ok := t.(interface{ Health() tunnel.Health })
	if id == "" || !ok { // Test connection: no session keeps the tunnel, nothing to watch
		return t, nil
	}
	wt := &watchedTunnel{Tunnel: t, stop: make(chan struct{}), done: make(chan struct{})}
	go wt.watch(w.bus, id, req.Settings["kind"], h, w.poll)
	return wt, nil
}

type watchedTunnel struct {
	conn.Tunnel
	once sync.Once
	stop chan struct{}
	done chan struct{}
}

// Close closes the tunnel, then the watcher publishes the final "closed".
func (w *watchedTunnel) Close() error {
	err := w.Tunnel.Close()
	w.once.Do(func() { close(w.stop) })
	<-w.done
	return err
}

func (w *watchedTunnel) watch(bus *events.Bus, id domain.ConnectionID, kind string, h interface{ Health() tunnel.Health }, every time.Duration) {
	defer close(w.done)
	var last TunnelStateEvent
	send := func(hl tunnel.Health) {
		ev := TunnelStateEvent{ConnectionID: id, Kind: kind, State: string(hl.State), Message: hl.Message, Restarts: hl.Restarts}
		if ev != last {
			last = ev
			bus.Publish(ev)
		}
	}
	t := time.NewTicker(every)
	defer t.Stop()
	send(h.Health())
	for {
		select {
		case <-w.stop:
			send(tunnel.Health{State: tunnel.StateClosed})
			return
		case <-t.C:
			send(h.Health())
		}
	}
}
