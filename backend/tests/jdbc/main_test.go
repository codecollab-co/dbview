// Package jdbc_test runs the JDBC bridge against H2 and HSQLDB, which run inside the Java sidecar,
// so no database server is needed. It needs a JDK (to build the sidecar once) and, the first time,
// network access to Maven Central for the two driver jars (cached in backend/bridge/build/drivers).
package jdbc_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/driver/jdbc"
)

var (
	testJar      string
	testJavaHome string
	testDrivers  string
	bridge       *jdbc.Bridge
)

func TestMain(m *testing.M) {
	os.Exit(setup(m))
}

func setup(m *testing.M) int {
	root, _ := filepath.Abs(filepath.Join("..", "..", "bridge"))
	testJavaHome = findJDK()
	if testJavaHome == "" {
		fmt.Println("SKIP: no JDK with javac found (set JAVA_HOME); the JDBC bridge tests need one to build the sidecar")
		return 0
	}
	testJar = filepath.Join(root, "build", "dbview-bridge.jar")
	if stale(testJar, filepath.Join(root, "src", "dbview", "bridge")) {
		cmd := exec.Command(filepath.Join(root, "build.sh")) // #nosec G204 -- our own script
		cmd.Env = append(os.Environ(), "JAVA_HOME="+testJavaHome)
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Printf("building the sidecar failed: %v\n%s\n", err, out)
			return 1
		}
	}
	testDrivers = filepath.Join(root, "build", "drivers")
	bridge = jdbc.NewBridge(jdbc.Config{JavaHome: testJavaHome, BridgeJar: testJar, DriversDir: testDrivers})
	defer bridge.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, s := range []jdbc.Spec{jdbc.H2, jdbc.HSQLDB} {
		if err := bridge.InstallDriver(ctx, s); err != nil {
			fmt.Printf("SKIP: the %s driver is not available: %v\n", s.Type.Name, err)
			return 0
		}
	}
	return m.Run()
}

func findJDK() string {
	for _, h := range []string{os.Getenv("JAVA_HOME"), "/opt/homebrew/opt/openjdk@25", "/opt/homebrew/opt/openjdk", "/usr/local/opt/openjdk"} {
		if h == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(h, "bin", "javac")); err == nil { // #nosec G703 -- fixed candidates
			return h
		}
	}
	return ""
}

// stale reports whether jar is missing or older than any file under src.
func stale(jar, src string) bool {
	st, err := os.Stat(jar)
	if err != nil {
		return true
	}
	newer := false
	_ = filepath.Walk(src, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.ModTime().After(st.ModTime()) {
			newer = true
		}
		return nil
	})
	return newer
}
