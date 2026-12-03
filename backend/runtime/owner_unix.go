//go:build unix

package runtime

import (
	"os"
	"syscall"

	"github.com/codecollab-co/dbview/core/errs"
)

// requirePrivate fails unless fi belongs to uid and is closed to group and others.
func requirePrivate(fi os.FileInfo, uid int, what string) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != uid {
		return errs.Newf(errs.PermissionDenied, "The %s is not owned by you.", what).
			WithHint("Another user may have put it there. Remove it and start the runtime again.")
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return errs.Newf(errs.PermissionDenied, "The %s can be reached by other users.", what).
			WithHint("Run `dbview runtime stop`, then start it again.")
	}
	return nil
}

func currentUID() int { return os.Getuid() }
