package tunnel

import (
	"regexp"
	"strconv"
)

// cliSpec is a spec served by a helper process that listens on a local port.
type cliSpec interface {
	Spec
	provider() cliProvider
}

// cliProvider is everything the supervisor needs to run one CLI-based tunnel.
// Each provider fills it in its own file; the flags live only there.
type cliProvider struct {
	label    string   // for messages: "AWS", "Azure"
	binaries []string // must be on PATH; the first is the main CLI
	hints    hintCtx
	// auth checks the sign-in before starting. needOutput means an empty stdout is a failed check.
	auth       *Cmd
	needOutput bool
	start      func(localPort int) Cmd
	ready      *regexp.Regexp // printed when the listener is up
}

func itoa(n int) string { return strconv.Itoa(n) }
