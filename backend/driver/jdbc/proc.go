package jdbc

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
)

// protocolVersion must equal PROTOCOL in the Java sidecar (bridge/src/dbview/bridge/Main.java).
const protocolVersion = 1

// maxFrame bounds one frame from the sidecar; a bigger length means the stream is corrupt.
const maxFrame = 64 << 20

// defaultKillGrace is how long a cancelled call may take to answer before the whole process is killed.
const defaultKillGrace = 5 * time.Second

// rpcError is the error object of a response.
type rpcError struct {
	Kind       string `json:"kind"` // sql, cancelled, driver, closed, bad_request, internal
	Message    string `json:"message"`
	SQLState   string `json:"sqlState"`
	VendorCode int    `json:"vendorCode"`
	Class      string `json:"class"`
}

func (e *rpcError) Error() string { return e.Kind + ": " + e.Message }

type reply struct {
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type helloInfo struct {
	Protocol  int    `json:"protocol"`
	Build     string `json:"build"`
	Java      string `json:"java"`
	VM        string `json:"vm"`
	MaxMemory int64  `json:"maxMemory"`
}

// proc is one running sidecar process and the framed JSON-RPC client for it.
type proc struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	wmu    sync.Mutex // one frame at a time on stdin
	stderr *tail

	mu      sync.Mutex
	pending map[int64]chan reply
	nextID  int64
	loaded  map[string]bool // driver ids already sent to the sidecar
	grace   time.Duration

	dead chan struct{} // closed when the process has exited
	info helloInfo
}

// tail keeps the last few KB of the sidecar's stderr for error messages.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 4096 {
		t.buf = t.buf[len(t.buf)-4096:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

// startProc runs java -jar and waits for a matching hello. The caller owns the process afterwards.
func startProc(ctx context.Context, java, jar string, args []string, grace time.Duration) (*proc, error) {
	cmd := exec.Command(java, append(append([]string{}, args...), "-jar", jar)...) // #nosec G204 -- the paths come from our own configuration
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	p := &proc{cmd: cmd, stdin: stdin, stderr: &tail{}, pending: map[int64]chan reply{}, loaded: map[string]bool{}, grace: grace, dead: make(chan struct{})}
	cmd.Stderr = p.stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go p.readLoop(bufio.NewReaderSize(stdout, 1<<16))
	hctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var h helloInfo
	if err := p.call(hctx, "hello", nil, &h, ""); err != nil {
		p.kill()
		if msg := p.stderr.String(); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	if h.Protocol != protocolVersion {
		p.kill()
		return nil, fmt.Errorf("the bridge speaks protocol %d, this DBView needs %d", h.Protocol, protocolVersion)
	}
	p.info = h
	return p, nil
}

func (p *proc) readLoop(r *bufio.Reader) {
	defer func() {
		_ = p.cmd.Wait()
		close(p.dead)
	}()
	var hdr [4]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return
		}
		n := binary.BigEndian.Uint32(hdr[:])
		if n > maxFrame {
			p.kill()
			return
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			return
		}
		var env struct {
			ID int64 `json:"id"`
			reply
		}
		if err := json.Unmarshal(buf, &env); err != nil {
			p.kill()
			return
		}
		p.mu.Lock()
		ch := p.pending[env.ID]
		delete(p.pending, env.ID)
		p.mu.Unlock()
		if ch != nil {
			ch <- env.reply
		} // else the caller gave up on this call
	}
}

func (p *proc) alive() bool {
	select {
	case <-p.dead:
		return false
	default:
		return true
	}
}

func (p *proc) kill() {
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}

// stop asks the sidecar to exit and kills it when it does not.
func (p *proc) stop() {
	if !p.alive() {
		return
	}
	_ = p.write(0, "shutdown", nil) // id 0 is never awaited
	_ = p.stdin.Close()
	select {
	case <-p.dead:
	case <-time.After(2 * time.Second):
		p.kill()
		<-p.dead
	}
}

func (p *proc) write(id int64, method string, params any) error {
	body, err := json.Marshal(struct {
		ID     int64  `json:"id"`
		Method string `json:"method"`
		Params any    `json:"params,omitempty"`
	}{id, method, params})
	if err != nil {
		return err
	}
	frame := make([]byte, 4+len(body))
	binary.BigEndian.PutUint32(frame, uint32(len(body))) // #nosec G115 -- bounded by maxFrame on the other side
	copy(frame[4:], body)
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_, err = p.stdin.Write(frame)
	return err
}

var errBridgeDied = errors.New("the Java bridge process stopped")

// call sends one request and decodes its result into out (nil to ignore it).
//
// When ctx ends first: if stmt names a statement, the statement is cancelled on
// the server and the call may take up to killGrace to answer before the whole
// process is killed; otherwise the call is abandoned and its late answer dropped.
// The returned error is then ctx's error, as the Driver contract wants.
func (p *proc) call(ctx context.Context, method string, params, out any, stmt string) error {
	ch := make(chan reply, 1)
	p.mu.Lock()
	p.nextID++
	id := p.nextID
	p.pending[id] = ch
	p.mu.Unlock()
	forget := func() {
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
	}
	if err := p.write(id, method, params); err != nil {
		forget()
		return errBridgeDied
	}
	select {
	case r := <-ch:
		return decode(r, out)
	case <-p.dead:
		return errBridgeDied
	case <-ctx.Done():
	}
	if stmt == "" {
		forget()
		return ctx.Err()
	}
	// Cancel on the server, on its own request id so the answer to this one stays routable.
	_ = p.cancelStmt(stmt)
	select {
	case <-ch:
	case <-p.dead:
	case <-time.After(p.grace):
		forget()
		p.kill()
	}
	return ctx.Err()
}

func (p *proc) cancelStmt(stmt string) error {
	p.mu.Lock()
	p.nextID++
	id := p.nextID
	p.mu.Unlock() // no pending entry: the answer is dropped
	return p.write(id, "stmt.cancel", map[string]string{"stmt": stmt})
}

func decode(r reply, out any) error {
	if r.Error != nil {
		return r.Error
	}
	if out == nil || len(r.Result) == 0 {
		return nil
	}
	return json.Unmarshal(r.Result, out)
}

// detail returns the sidecar's last stderr lines, for error details.
func (p *proc) detail() string { return p.stderr.String() }

// asErr gives a call error its errs shape for failures that are about the bridge, not the database.
func bridgeErr(err error, p *proc) error {
	if errors.Is(err, errBridgeDied) {
		e := errs.Wrap(errs.ConnFailed, "The Java bridge stopped unexpectedly.", err).WithHint("Open the connection again; the bridge restarts on its own.")
		if d := p.detail(); d != "" {
			e = e.WithDetail(d)
		}
		return e
	}
	return nil
}
