package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

// connectionFlagAlias is the reference CLI's name for the connection. It is accepted but not listed in any --help
// (the connection is an argument here); `--data-source-id pg` means the same as `pg` right after the command name.
const connectionFlagAlias = "--data-source-id"

// withConnectionAlias moves --data-source-id <value> (or =value) into the connection argument of the command it is used
// with, when that command takes one. Any other command keeps its arguments, so cobra reports the unknown flag as before.
func withConnectionAlias(root *cobra.Command, args []string) []string {
	at := -1
	for i, a := range args {
		if a == "--" {
			break
		}
		if a == connectionFlagAlias || strings.HasPrefix(a, connectionFlagAlias+"=") {
			at = i
			break
		}
	}
	if at < 0 {
		return args
	}
	value, rest := "", append([]string{}, args[:at]...)
	if v, ok := strings.CutPrefix(args[at], connectionFlagAlias+"="); ok {
		value, rest = v, append(rest, args[at+1:]...)
	} else if at+1 < len(args) {
		value, rest = args[at+1], append(rest, args[at+2:]...)
	} else {
		return args
	}
	cmd, _, err := root.Find(rest)
	if err != nil || cmd == nil || !takesConnection(cmd) {
		return args
	}
	// insert after the last word of the command path (flags before it, such as --json, do not count)
	path := strings.Fields(cmd.CommandPath())[1:]
	seen, insert := 0, len(rest)
	for i, a := range rest {
		if seen < len(path) && a == path[seen] {
			if seen++; seen == len(path) {
				insert = i + 1
				break
			}
		}
	}
	if seen < len(path) {
		return args
	}
	return append(rest[:insert:insert], append([]string{value}, rest[insert:]...)...)
}

// takesConnection reports whether the first argument of the command is a connection (`<connection>` or `[connection]`).
func takesConnection(cmd *cobra.Command) bool {
	use := strings.Fields(cmd.Use)
	return len(use) > 1 && (use[1] == "<connection>" || use[1] == "[connection]")
}
