package cli

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/contract"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/buildinfo"
)

type versionData struct {
	buildinfo.Info
	ContractVersion int `json:"contractVersion"`
}

func (a *app) versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the DBView version",
		Args:  cobra.NoArgs,
		RunE: a.run(func(context.Context) (Result, error) {
			info := buildinfo.Get()
			human := fmt.Sprintf("dbview %s", info.Version)
			if info.Commit != "" {
				human += " (" + info.Commit + ")"
			}
			human += fmt.Sprintf(", contract %d", contract.Version)
			return Result{Data: versionData{Info: info, ContractVersion: contract.Version}, Human: human}, nil
		}),
	}
}

type statusData struct {
	// Summary is one line an agent can read first.
	Summary         string `json:"summary"`
	Version         string `json:"version"`
	ContractVersion int    `json:"contractVersion"`
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	GoVersion       string `json:"goVersion"`
	// DataFolder is where connections, history and logs live; it appears once the CLI knows the path.
	DataFolder *dataFolder   `json:"dataFolder,omitempty"`
	Skills     []skillStatus `json:"skills,omitempty"`
	// Runtime is set when this build has runtime support: whether the background runtime answers,
	// and what it serves. Error says why it could not be asked (for example a version mismatch).
	Runtime *runtimeState `json:"runtime,omitempty"`
	// App is the desktop program: whether it is installed next to dbview and running. It needs a data folder.
	App *appData `json:"app,omitempty"`
}

type runtimeState struct {
	Running bool   `json:"running"`
	PID     int    `json:"pid,omitempty"`
	MCP     bool   `json:"mcp"`
	Error   string `json:"error,omitempty"`
}

type dataFolder struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
}

// statusCmd reports what exists today. Runtime, app, MCP and Java fields are
// added by the phases that build them (see _plan_docs/01-build-plan.md).
func (a *app) statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the state of DBView on this machine",
		Args:  cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			d := statusData{
				Version: buildinfo.Get().Version, ContractVersion: contract.Version,
				OS: a.env.OS, Arch: a.env.Arch, GoVersion: a.env.GoVer, Skills: a.skillStatuses(),
			}
			human := fmt.Sprintf("dbview %s on %s/%s (%s), contract %d", d.Version, d.OS, d.Arch, d.GoVersion, d.ContractVersion)
			d.Summary = human
			if a.env.Home != "" {
				_, err := os.Stat(filepath.Join(a.env.Home, "app.db"))
				d.DataFolder = &dataFolder{Path: a.env.Home, Exists: err == nil}
				if err == nil {
					human += "\ndata folder: " + a.env.Home
				} else {
					human += "\ndata folder: " + a.env.Home + " (created on first use)"
				}
			}
			for _, sk := range d.Skills {
				human += "\nskill " + sk.Client + ": " + sk.State
			}
			if a.env.Agent != nil {
				d.Runtime = a.env.Agent.runtimeState(ctx)
				switch {
				case d.Runtime.Error != "":
					human += "\nruntime: not reachable (" + d.Runtime.Error + ")"
				case d.Runtime.Running:
					human += fmt.Sprintf("\nruntime: running (pid %d), mcp %t", d.Runtime.PID, d.Runtime.MCP)
				default:
					human += "\nruntime: not running"
				}
			}
			if a.env.Home != "" {
				if st, err := a.appState(); err == nil {
					d.App = &st
					switch {
					case st.Running:
						human += fmt.Sprintf("\napp: running (pid %d)", st.PID)
					case st.Installed:
						human += "\napp: not running"
					default:
						human += "\napp: not installed"
					}
				}
			}
			return Result{Data: d, Human: human}, nil
		}),
	}
}

var completionShells = []string{"bash", "zsh", "fish", "powershell"}

// completionPath is the standard per-user place a shell loads completions from, without editing any profile.
// bash-completion and fish load their folders by themselves; zsh and PowerShell need one line in the profile,
// which `completions --install` prints but never writes.
func (a *app) completionPath(shell string) (path, note string, err error) {
	home := a.env.UserHome
	if home == "" {
		return "", "", errs.New(errs.Internal, "There is no home folder to install a completion into.").WithHint("Print the script and save it yourself: `dbview completions " + shell + " > file`.")
	}
	xdg := func(env, fallback string) string {
		if v := os.Getenv(env); v != "" {
			return v
		}
		return filepath.Join(home, fallback)
	}
	switch shell {
	case "bash":
		return filepath.Join(xdg("XDG_DATA_HOME", ".local/share"), "bash-completion", "completions", "dbview"), "", nil
	case "zsh":
		dir := filepath.Join(home, ".zfunc")
		return filepath.Join(dir, "_dbview"), "Add this to ~/.zshrc before compinit, if it is not there: fpath=(" + dir + " $fpath)", nil
	case "fish":
		return filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "fish", "completions", "dbview.fish"), "", nil
	case "powershell":
		p := filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "dbview", "completions", "dbview.ps1")
		return p, "Add this line to your PowerShell profile: . " + p, nil
	}
	return "", "", errs.Newf(errs.InvalidArgument, "unknown shell %q", shell).WithHint("Use bash, zsh, fish or powershell.")
}

type completionInstall struct {
	Shell     string `json:"shell"`
	Path      string `json:"path"`
	Installed bool   `json:"installed"`
	Unchanged bool   `json:"unchanged,omitempty"`
	Note      string `json:"note,omitempty"`
}

func (a *app) completionsCmd(root *cobra.Command) *cobra.Command {
	var install, printPath, yes bool
	cmd := &cobra.Command{
		Use:   "completions [bash|zsh|fish|powershell]",
		Short: "Print or install a shell completion script",
		Long: "Print the completion script for a shell. Without an argument the shell is taken from $SHELL.\n\n" +
			"--install writes the script to the standard per-user completions folder of that shell. It prints the path and asks\n" +
			"first (or use --yes). It never edits a shell profile: for zsh and PowerShell it prints the one line to add yourself.\n" +
			"--print-path only shows where --install would write.",
		Example:   "  source <(dbview completions zsh)\n  dbview completions --print-path\n  dbview completions fish --install --yes\n  dbview completions bash > /etc/bash_completion.d/dbview",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: completionShells,
		RunE: func(cmd *cobra.Command, args []string) error {
			shell := filepath.Base(os.Getenv("SHELL"))
			if len(args) == 1 {
				shell = args[0]
			}
			if !slices.Contains(completionShells, shell) {
				return errs.Newf(errs.InvalidArgument, "unknown shell %q", shell).WithHint("Use bash, zsh, fish or powershell.")
			}
			gen := func(w io.Writer) error {
				switch shell {
				case "bash":
					return root.GenBashCompletionV2(w, true)
				case "zsh":
					return root.GenZshCompletion(w)
				case "fish":
					return root.GenFishCompletion(w, true)
				}
				return root.GenPowerShellCompletionWithDesc(w)
			}
			if install && printPath {
				return errs.New(errs.InvalidArgument, "Use --install or --print-path, not both.")
			}
			if !install && !printPath {
				return gen(a.env.Out)
			}
			return a.run(func(context.Context) (Result, error) {
				path, note, err := a.completionPath(shell)
				if err != nil {
					return Result{}, err
				}
				d := completionInstall{Shell: shell, Path: path, Note: note}
				if printPath {
					return Result{Data: d, Human: path}, nil
				}
				var script bytes.Buffer
				if err := gen(&script); err != nil {
					return Result{}, errs.Wrap(errs.Internal, "Could not generate the completion script.", err)
				}
				if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, script.Bytes()) { //nolint:gosec // our own completion path
					d.Installed, d.Unchanged = true, true
					return Result{Data: d, Human: "The " + shell + " completion is already installed: " + path}, nil
				}
				if !yes {
					if a.asJSON {
						return Result{}, needsYes("Installing the "+shell+" completion into "+path, "write it")
					}
					_, _ = fmt.Fprintf(a.env.Err, "Write the %s completion to %s? [y/N] ", shell, path)
					answer, _ := bufio.NewReader(a.env.In).ReadString('\n')
					if ans := strings.ToLower(strings.TrimSpace(answer)); ans != "y" && ans != "yes" {
						return Result{}, needsYes("Installing the "+shell+" completion into "+path, "write it")
					}
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // completion folders are normally world-readable
					return Result{}, errs.Wrap(errs.Internal, "Could not create the completions folder.", err).WithDetail(filepath.Dir(path))
				}
				if err := os.WriteFile(path, script.Bytes(), 0o644); err != nil { //nolint:gosec // a completion script is not secret
					return Result{}, errs.Wrap(errs.Internal, "Could not write the completion script.", err).WithDetail(path)
				}
				d.Installed = true
				human := "Installed the " + shell + " completion: " + path
				if note != "" {
					human += "\n" + note
				}
				return Result{Data: d, Human: human}, nil
			})(cmd, args)
		},
	}
	cmd.Flags().BoolVar(&install, "install", false, "write the script to the standard user location (asks first, unless --yes)")
	cmd.Flags().BoolVar(&printPath, "print-path", false, "show where --install would write, and write nothing")
	cmd.Flags().BoolVar(&yes, "yes", false, "with --install: do not ask")
	return cmd
}

// runtimeState asks the runtime for its state; a failure is reported, not returned, so status still works.
func (ae *AgentEnv) runtimeState(ctx context.Context) *runtimeState {
	c, err := ae.dialRuntime(ctx)
	if err != nil {
		return &runtimeState{Error: errs.From(err).Message}
	}
	if c == nil {
		return &runtimeState{}
	}
	defer c.Close()
	st, err := c.Status(ctx)
	if err != nil {
		return &runtimeState{Error: errs.From(err).Message}
	}
	return &runtimeState{Running: true, PID: st.PID, MCP: st.MCP.Serving}
}
