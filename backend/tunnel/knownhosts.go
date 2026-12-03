package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/codecollab-co/dbview/core/errs"
)

// hostChecker verifies SSH server keys against a known_hosts file. A server that
// is not in the file is asked about (trust on first use); a server whose key
// differs from the recorded one is always refused.
type hostChecker struct {
	ctx   context.Context
	path  string
	trust func(ctx context.Context, k HostKey) (bool, error)

	err      error    // why the handshake was refused, for a clear message
	wantAlgs []string // set when the server offered a key type we have no record of
}

var errWrongKeyType = errors.New("known host uses another key type")

func (h *hostChecker) callback(hostname string, remote net.Addr, key ssh.PublicKey) error {
	if err := os.MkdirAll(filepath.Dir(h.path), 0o700); err != nil {
		return h.fail(errs.Wrap(errs.TunnelFailed, "Could not create the known hosts file.", err))
	}
	if f, err := os.OpenFile(h.path, os.O_CREATE|os.O_RDONLY, 0o600); err == nil { // #nosec G304 -- DBView's own file
		_ = f.Close()
	} else {
		return h.fail(errs.Wrap(errs.TunnelFailed, "Could not read the known hosts file.", err).WithDetail(h.path))
	}
	check, err := knownhosts.New(h.path) // re-read every time: another tunnel may have added a line
	if err != nil {
		return h.fail(errs.Wrap(errs.TunnelFailed, "The known hosts file is not valid.", err).WithDetail(h.path).
			WithHint("Fix or remove the broken line in that file."))
	}
	err = check(hostname, remote, key)
	if err == nil {
		return nil
	}
	var ke *knownhosts.KeyError
	var re *knownhosts.RevokedError
	switch {
	case errors.As(err, &re):
		return h.fail(errs.New(errs.TunnelFailed, "The SSH server's host key was revoked.").WithDetail(hostname).
			WithHint("Do not connect. Ask the server's owner about the key."))
	case errors.As(err, &ke) && len(ke.Want) == 0:
		return h.unknown(hostname, key)
	case errors.As(err, &ke):
		for _, w := range ke.Want {
			if w.Key.Type() == key.Type() {
				return h.fail(errs.New(errs.TunnelFailed, "The SSH server's host key has changed. DBView did not connect.").
					WithDetail(fmt.Sprintf("%s presented %s; %s:%d has %s", hostname, ssh.FingerprintSHA256(key), w.Filename, w.Line, ssh.FingerprintSHA256(w.Key))).
					WithHint("This can mean someone is intercepting the connection. If the server was rebuilt, remove its line from " + h.path + " and connect again."))
			}
		}
		for _, w := range ke.Want {
			h.wantAlgs = append(h.wantAlgs, algorithmsFor(w.Key.Type())...)
		}
		return errWrongKeyType
	}
	return h.fail(errs.Wrap(errs.TunnelFailed, "The SSH host key could not be checked.", err))
}

func (h *hostChecker) unknown(hostname string, key ssh.PublicKey) error {
	k := HostKey{Host: hostname, Type: key.Type(), Fingerprint: ssh.FingerprintSHA256(key)}
	if h.trust == nil {
		return h.fail(errs.New(errs.TunnelFailed, "DBView has not seen this SSH server before.").
			WithDetail(k.Host + " " + k.Type + " " + k.Fingerprint).WithNextAction("trust_host_key").
			WithHint("Check that the fingerprint matches the server's, then trust it to continue."))
	}
	ok, err := h.trust(h.ctx, k)
	if err != nil {
		return h.fail(errs.From(err))
	}
	if !ok {
		return h.fail(errs.New(errs.Cancelled, "The SSH server was not trusted.").WithDetail(k.Host + " " + k.Fingerprint))
	}
	f, err := os.OpenFile(h.path, os.O_APPEND|os.O_WRONLY, 0o600) // #nosec G304 -- DBView's own file
	if err != nil {
		return h.fail(errs.Wrap(errs.TunnelFailed, "Could not save the server's key.", err).WithDetail(h.path))
	}
	defer func() { _ = f.Close() }()
	if _, err := fmt.Fprintln(f, knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)); err != nil {
		return h.fail(errs.Wrap(errs.TunnelFailed, "Could not save the server's key.", err).WithDetail(h.path))
	}
	return nil
}

func (h *hostChecker) fail(err *errs.Error) error {
	h.err = err
	return err
}

// algorithmsFor lists the signature algorithms of a host key type, so the client offers the one on record.
func algorithmsFor(keyType string) []string {
	if keyType == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
	}
	return []string{keyType}
}
