package runtime

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// ErrNotRunning means no runtime answers on the socket (none was started, or it left a stale socket).
var ErrNotRunning = errors.New("the DBView runtime is not running")

// Tokens is where the control token lives: the system keychain in real use.
type Tokens interface {
	Get(ref string) (domain.Secret, error)
	Set(ref string, value domain.Secret) error
	Delete(ref string) error
}

// Dir is the runtime's private folder inside the data folder.
func Dir(home string) string { return filepath.Join(home, "runtime") }

// SocketPath is the control socket inside the data folder.
func SocketPath(home string) string { return filepath.Join(Dir(home), "control.sock") }

// LogPath is where a background runtime writes its log.
func LogPath(home string) string { return filepath.Join(Dir(home), "runtime.log") }

// TokenRef names the keychain entry of the control token of the socket at path.
// The socket is part of the name so two data folders never share a token.
func TokenRef(socket string) string {
	sum := sha256.Sum256([]byte(socket))
	return "runtime/" + hex.EncodeToString(sum[:6])
}

// newToken returns 32 random bytes as text.
func newToken() (domain.Secret, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", errs.Wrap(errs.Internal, "Could not make a token.", err)
	}
	return domain.Secret(base64.RawURLEncoding.EncodeToString(b)), nil
}

// NewToken returns a fresh random token (used for the MCP endpoint too).
func NewToken() (domain.Secret, error) { return newToken() }

// maxSocketPath is below the smallest sockaddr_un limit (104 on macOS and BSD).
const maxSocketPath = 100

// CheckSocketPath refuses a control socket path the operating system cannot bind, so a caller can say so before it spawns anything.
func CheckSocketPath(path string) error { return checkSocketPath(path) }

func checkSocketPath(path string) error {
	if len(path) > maxSocketPath {
		return errs.Newf(errs.InvalidArgument, "The socket path is longer than %d characters.", maxSocketPath).
			WithHint("Use a shorter data folder (DBVIEW_HOME).")
	}
	return nil
}

// isRefused reports a dial error that means nobody listens on the socket.
func isRefused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist)
}
