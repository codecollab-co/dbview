package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/errs"
)

// maxLogBytes is the size at which the CLI log is moved aside to cli.log.1.
const maxLogBytes = 1 << 20

// logKinds are the logs `dbview logs` can show. "cli" is written by this program, one line per
// command; "app" is written by the desktop app and the runtime.
var logKinds = []string{"cli", "app"}

func (a *app) logPath(kind string) string {
	name := map[string]string{"cli": "cli.log", "app": "dbview.log"}[kind]
	return filepath.Join(a.env.Home, "logs", name)
}

// logRun appends one line about a finished command: time, command path, exit code and error
// code. It never writes arguments, SQL or values, because those can hold secrets. It is best
// effort: a log that cannot be written must not fail the command.
func (a *app) logRun(cmd *cobra.Command, code int, err error) {
	if a.env.Home == "" || cmd == nil || cmd.CommandPath() == "dbview logs" {
		return
	}
	path := a.logPath("cli")
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	if fi, statErr := os.Stat(path); statErr == nil && fi.Size() > maxLogBytes {
		_ = os.Rename(path, path+".1")
	}
	f, openErr := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // path is built from the data folder
	if openErr != nil {
		return
	}
	defer func() { _ = f.Close() }()
	line := fmt.Sprintf("%s exit=%d %s", a.env.Now().UTC().Format(time.RFC3339), code, cmd.CommandPath())
	if err != nil {
		line += " " + string(toCoreError(err).Code)
	}
	_, _ = fmt.Fprintln(f, line)
}

func (a *app) logsCmd() *cobra.Command {
	var lines int
	var follow bool
	cmd := &cobra.Command{
		Use:   "logs [cli|app]",
		Short: "Show the DBView logs (plain text, never JSON)",
		Long: "Show the last lines of a log. `cli` (the default) has one line per dbview command: time, exit code, command and error code.\n" +
			"`app` is the desktop app and runtime log. Use --follow to keep reading new lines until interrupted.",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: logKinds,
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := "cli"
			if len(args) == 1 {
				kind = args[0]
			}
			if kind != "cli" && kind != "app" {
				return errs.Newf(errs.InvalidArgument, "Unknown log %q.", kind).WithHint("Use cli or app.")
			}
			if lines < 1 {
				return errs.New(errs.InvalidArgument, "--lines must be at least 1.")
			}
			if a.env.Home == "" {
				return errs.New(errs.NotFound, "There is no DBView data folder.")
			}
			return a.showLog(cmd.Context(), a.logPath(kind), lines, follow)
		},
	}
	cmd.Flags().IntVarP(&lines, "lines", "n", 100, "how many of the last lines to show")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "keep printing new lines until interrupted")
	return cmd
}

func (a *app) showLog(ctx context.Context, path string, lines int, follow bool) error {
	f, err := os.Open(path) //nolint:gosec // path is built from the data folder
	if err != nil {
		if os.IsNotExist(err) {
			return errs.New(errs.NotFound, "That log has no lines yet.").WithDetail(path)
		}
		return errs.Wrap(errs.Internal, "Could not open the log.", err)
	}
	defer func() { _ = f.Close() }()

	// Only the tail of a large file is read.
	fi, err := f.Stat()
	if err != nil {
		return errs.Wrap(errs.Internal, "Could not read the log.", err)
	}
	start := max(fi.Size()-4*maxLogBytes, 0)
	if _, err = f.Seek(start, io.SeekStart); err != nil {
		return errs.Wrap(errs.Internal, "Could not read the log.", err)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return errs.Wrap(errs.Internal, "Could not read the log.", err)
	}
	all := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if start > 0 && len(all) > 0 {
		all = all[1:] // the first line was cut in the middle
	}
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	if len(all) > 0 && (len(all) != 1 || all[0] != "") {
		if _, err = fmt.Fprintln(a.env.Out, strings.Join(all, "\n")); err != nil {
			return err
		}
	}
	if !follow {
		return nil
	}
	offset := start + int64(len(data))
	for {
		select {
		case <-ctx.Done():
			return nil // interrupting a follow is how it ends
		case <-time.After(200 * time.Millisecond):
		}
		fi, err := os.Stat(path)
		if err != nil {
			continue // moved aside for a moment during rotation
		}
		if fi.Size() < offset {
			offset = 0 // rotated: read the new file from its start
		}
		if fi.Size() == offset {
			continue
		}
		g, err := os.Open(path) //nolint:gosec // same path as above
		if err != nil {
			continue
		}
		_, _ = g.Seek(offset, io.SeekStart)
		var buf bytes.Buffer
		n, _ := io.Copy(&buf, g)
		_ = g.Close()
		offset += n
		if _, err = a.env.Out.Write(buf.Bytes()); err != nil {
			return err
		}
	}
}
