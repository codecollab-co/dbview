// Package jdbc reaches databases through JDBC drivers. It starts one Java
// sidecar (backend/bridge) per Bridge, talks to it with framed JSON-RPC on
// stdio (see _architecture_docs/04-jdbc-bridge-architecture.md) and exposes each
// database type as an ordinary driver.Driver.
package jdbc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/driver"
)

// Config says where the pieces are. Zero values mean the defaults.
type Config struct {
	// JavaHome is a JDK or JRE folder. Empty searches, in order: DBVIEW_JAVA_HOME,
	// ~/.dbview/runtime, JAVA_HOME, macOS java_home, common Homebrew folders, PATH.
	JavaHome string
	// BridgeJar is dbview-bridge.jar. Empty uses DBVIEW_BRIDGE_JAR, then the
	// folder of the executable, then ~/.dbview/bridge.
	BridgeJar string
	// DriversDir holds one folder of JDBC jars per driver id. Default ~/.dbview/drivers.
	DriversDir string
	// MaxHeapMB caps the sidecar's heap. Default 512.
	MaxHeapMB int
	// JavaHomeOnly uses JavaHome and never searches elsewhere, so a pinned runtime is the only one tried.
	JavaHomeOnly bool
	// KillGrace is how long a cancelled statement may take to stop before the sidecar is killed. Default 5 seconds.
	KillGrace time.Duration
	// IdleTimeout stops the sidecar after this long with no open session. Default 10 minutes.
	IdleTimeout time.Duration
}

// Default is the bridge shared by every JDBC database type of the app. No process starts until a session opens.
var Default = NewBridge(Config{})

// Bridge owns the sidecar process. One process serves every database type.
type Bridge struct {
	cfg Config

	mu    sync.Mutex
	httpc *http.Client
	p     *proc
	users int
	idle  *time.Timer
}

// NewBridge returns a bridge that starts its process on first use.
func NewBridge(cfg Config) *Bridge {
	if cfg.MaxHeapMB == 0 {
		cfg.MaxHeapMB = 512
	}
	if cfg.KillGrace == 0 {
		cfg.KillGrace = defaultKillGrace
	}
	if cfg.IdleTimeout == 0 {
		cfg.IdleTimeout = 10 * time.Minute
	}
	return &Bridge{cfg: cfg}
}

// Register adds a database type backed by this bridge to a registry.
func (b *Bridge) Register(r *driver.Registry, s Spec) { r.Register(s.Type, b.Driver(s)) }

// Close stops the sidecar. Open sessions end with CONN_FAILED.
func (b *Bridge) Close() {
	b.mu.Lock()
	p := b.p
	b.p = nil
	b.mu.Unlock()
	if p != nil {
		p.stop()
	}
}

// Java reports the Java runtime the sidecar runs on, starting it if needed.
func (b *Bridge) Java(ctx context.Context) (version string, err error) {
	p, err := b.acquire(ctx)
	if err != nil {
		return "", err
	}
	defer b.release(p)
	return p.info.Java, nil
}

// driversDir is where drivers are written: DriversDir, DBVIEW_DRIVERS_DIR, else <data folder>/drivers (DBVIEW_HOME, so a
// throwaway home isolates uploads and deletes too).
func (b *Bridge) driversDir() string {
	home := firstNonEmpty(os.Getenv("DBVIEW_HOME"), dbviewHome())
	return firstNonEmpty(b.cfg.DriversDir, os.Getenv("DBVIEW_DRIVERS_DIR"), filepath.Join(home, "drivers"))
}

// legacyDriversDir is the folder older versions used (~/.dbview/drivers). It is only read, and only when the data folder
// is somewhere else and no folder was named by hand. "" means there is no such fallback.
func (b *Bridge) legacyDriversDir() string {
	if b.cfg.DriversDir != "" || os.Getenv("DBVIEW_DRIVERS_DIR") != "" || os.Getenv("DBVIEW_HOME") == "" {
		return ""
	}
	old := filepath.Join(dbviewHome(), "drivers")
	if old == b.driversDir() {
		return ""
	}
	return old
}

// jarDir is the folder to load a driver's jars from: the data folder's, or the legacy one when only that has jars.
func (b *Bridge) jarDir(id string) (dir string, legacy bool) {
	dir = filepath.Join(b.driversDir(), id)
	if jars, _ := filepath.Glob(filepath.Join(dir, "*.jar")); len(jars) > 0 {
		return dir, false
	}
	if old := b.legacyDriversDir(); old != "" {
		if jars, _ := filepath.Glob(filepath.Join(old, id, "*.jar")); len(jars) > 0 {
			return filepath.Join(old, id), true
		}
	}
	return dir, false
}

func dbviewHome() string {
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".dbview")
	}
	return ".dbview"
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// acquire returns the running sidecar, starting it when needed, and counts one user.
func (b *Bridge) acquire(ctx context.Context) (*proc, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.idle != nil {
		b.idle.Stop()
		b.idle = nil
	}
	if b.p == nil || !b.p.alive() {
		p, err := b.start(ctx)
		if err != nil {
			return nil, err
		}
		b.p, b.users = p, 0
	}
	b.users++
	return b.p, nil
}

// release gives a user back; the sidecar stops after IdleTimeout with none left.
func (b *Bridge) release(p *proc) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.p != p {
		return
	}
	if b.users--; b.users > 0 {
		return
	}
	b.idle = time.AfterFunc(b.cfg.IdleTimeout, func() {
		b.mu.Lock()
		if b.p != p || b.users > 0 {
			b.mu.Unlock()
			return
		}
		b.p = nil
		b.mu.Unlock()
		p.stop()
	})
}

func (b *Bridge) start(ctx context.Context) (*proc, error) {
	jar, err := b.findJar()
	if err != nil {
		return nil, err
	}
	args := []string{
		"-XX:+UseSerialGC", "-XX:-UsePerfData", "-XX:+ExitOnOutOfMemoryError", "-Xshare:auto", "-Djava.awt.headless=true",
		"-Xmx" + strconv.Itoa(b.cfg.MaxHeapMB) + "m",
	}
	tried := 0
	var last error
	seen := map[string]bool{}
	// The configured locations first; searching the machine (java_home, Homebrew, PATH) costs a process start of its own.
	for _, search := range []bool{false, true} {
		if search && b.cfg.JavaHomeOnly {
			break
		}
		for _, java := range b.javaCandidates(search) {
			if seen[java] {
				continue
			}
			seen[java] = true
			tried++
			p, err := startProc(ctx, java, jar, args, b.cfg.KillGrace)
			if err == nil {
				return p, nil
			}
			if ctx.Err() != nil {
				return nil, errs.From(ctx.Err())
			}
			last = fmt.Errorf("%s: %w", java, err)
		}
	}
	e := errs.New(errs.JavaMissing, "Java 17 or newer is needed for this database and was not found.").
		WithHint("Install a JDK or JRE 17 or newer (for example `brew install openjdk@25`), or set DBVIEW_JAVA_HOME to its folder.").
		WithNextAction("install_java")
	if last != nil {
		e.Cause = last
		e = e.WithDetail(fmt.Sprintf("%d candidate(s) tried; last: %v", tried, last))
	}
	return nil, e
}

func (b *Bridge) findJar() (string, error) {
	var tried []string
	cands := []string{b.cfg.BridgeJar, os.Getenv("DBVIEW_BRIDGE_JAR")}
	if exe, err := os.Executable(); err == nil {
		cands = append(cands, filepath.Join(filepath.Dir(exe), "dbview-bridge.jar"), filepath.Join(filepath.Dir(exe), "bridge", "dbview-bridge.jar"))
	}
	cands = append(cands, filepath.Join(dbviewHome(), "bridge", "dbview-bridge.jar"))
	for _, c := range cands {
		if c == "" {
			continue
		}
		if st, err := os.Stat(c); err == nil && !st.IsDir() { // #nosec G703 -- configured locations, not user input
			return c, nil
		}
		tried = append(tried, c)
	}
	return "", errs.New(errs.Internal, "The DBView JDBC bridge file (dbview-bridge.jar) was not found.").
		WithHint("Build it with backend/bridge/build.sh, or set DBVIEW_BRIDGE_JAR.").WithDetail("looked in: " + strings.Join(tried, ", "))
}

// javaCandidates lists java executables to try. The first call (search false) returns the configured
// places; the second adds what a search of the machine finds. It never trusts PATH alone: on macOS
// /usr/bin/java is a stub that exists without a runtime.
func (b *Bridge) javaCandidates(search bool) []string {
	exe := "java"
	if runtime.GOOS == "windows" {
		exe = "java.exe"
	}
	var homes []string
	add := func(h string) {
		if h != "" {
			homes = append(homes, h)
		}
	}
	if !search {
		add(b.cfg.JavaHome)
		if !b.cfg.JavaHomeOnly {
			add(os.Getenv("DBVIEW_JAVA_HOME"))
			add(filepath.Join(dbviewHome(), "runtime"))
			add(os.Getenv("JAVA_HOME"))
		}
		return b.existing(homes, exe, false)
	}
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("/usr/libexec/java_home", "-v", "17+").Output(); err == nil { // #nosec G204 -- fixed system tool
			add(strings.TrimSpace(string(out)))
		}
		for _, prefix := range []string{"/opt/homebrew/opt", "/usr/local/opt"} {
			for _, v := range []string{"openjdk", "openjdk@25", "openjdk@21", "openjdk@17"} {
				add(filepath.Join(prefix, v))
			}
		}
	}
	return b.existing(homes, exe, true)
}

// existing keeps the java executables that exist, once each, and optionally adds the one on PATH.
func (b *Bridge) existing(homes []string, exe string, withPath bool) []string {
	seen := map[string]bool{}
	var out []string
	for _, h := range homes {
		p := filepath.Join(h, "bin", exe)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if p, err := exec.LookPath(exe); withPath && err == nil && !seen[p] {
		out = append(out, p)
	}
	return out
}

// ensureDriver sends a driver's jars to the sidecar once per process.
func (b *Bridge) ensureDriver(ctx context.Context, p *proc, s Spec) error {
	p.mu.Lock()
	done := p.loaded[s.DriverID]
	p.mu.Unlock()
	if done {
		return nil
	}
	dir, _ := b.jarDir(s.DriverID)
	jars, err := filepath.Glob(filepath.Join(dir, "*.jar"))
	if err != nil || len(jars) == 0 {
		return s.missingDriver(b.driversDir())
	}
	sort.Strings(jars)
	if err := p.call(ctx, "drivers.load", map[string]any{"id": s.DriverID, "jars": jars}, nil, ""); err != nil {
		var re *rpcError
		if errors.As(err, &re) {
			return errs.Wrap(errs.DriverMissing, "The JDBC driver files could not be loaded.", err).WithDetail(re.Message).
				WithHint("Check that the folder " + dir + " holds the vendor's JDBC jar.")
		}
		return err
	}
	p.mu.Lock()
	p.loaded[s.DriverID] = true
	p.mu.Unlock()
	return nil
}
