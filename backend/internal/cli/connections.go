package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/conn"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// connectionView is a connection as the CLI prints it: no password, and a flag for whether one is stored.
type connectionView struct {
	domain.Connection
	HasPassword bool   `json:"hasPassword"`
	Group       string `json:"group,omitempty"` // the group's name when the connection is in one
}

func view(c domain.Connection) connectionView {
	return connectionView{Connection: c, HasPassword: c.HasPassword()}
}

func (a *app) typesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "types",
		Short: "List the database types DBView can connect to",
		Args:  cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			types, err := s.Core.Types(ctx)
			if err != nil {
				return Result{}, err
			}
			rows := [][]string{{"ID", "NAME", "DEFAULT PORT"}}
			for _, t := range types {
				port := strconv.Itoa(t.DefaultPort)
				if t.FileBased {
					port = "(file)"
				}
				rows = append(rows, []string{t.ID, t.Name, port})
			}
			return Result{Data: types, Human: table(rows)}, nil
		}),
	}
}

func (a *app) connectionsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "connections", Short: "Manage saved connections"}
	cmd.AddCommand(a.connListCmd(), a.connGetCmd(), a.connCreateCmd(), a.connUpdateCmd(), a.connDeleteCmd(), a.connTestCmd(),
		a.connExportCmd(), a.connImportCmd(), a.connGroupsCmd())
	return cmd
}

// maxDatabaseCell is the widest DATABASE cell of the table; the JSON always has the full value.
const maxDatabaseCell = 32

// shortTail cuts a long value from the front and keeps the end, which is the part that tells SQLite files apart.
func shortTail(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return "..." + string(r[len(r)-(limit-3):])
}

func (a *app) connListCmd() *cobra.Command {
	var group string
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List saved connections",
		Example: "  dbview connections list --json\n  dbview connections list --group Production\n  dbview connections list --page-no 2 --page-size 20",
		Args:    cobra.NoArgs,
	}
	cmd.Flags().StringVar(&group, "group", "", "only the connections in this group (name or id); \"none\" lists the ungrouped ones")
	pageNo, pageSize := pageFlags(cmd)
	cmd.RunE = a.run(func(ctx context.Context) (Result, error) {
		s, err := a.svc(ctx)
		if err != nil {
			return Result{}, err
		}
		list, err := s.Core.ListConnections(ctx)
		if err != nil {
			return Result{}, err
		}
		groupNames := map[domain.GroupID]string{}
		if group != "" || slices.ContainsFunc(list, func(c domain.Connection) bool { return c.GroupID != "" }) {
			groups, err := s.Connections.ListGroups(ctx)
			if err != nil {
				return Result{}, err
			}
			for _, g := range groups {
				groupNames[g.ID] = g.Name
			}
		}
		if group != "" {
			want := domain.GroupID("")
			if !strings.EqualFold(group, "none") {
				g, err := s.Connections.ResolveGroup(ctx, group)
				if err != nil {
					return Result{}, err
				}
				want = g.ID
			}
			list = slices.DeleteFunc(slices.Clone(list), func(c domain.Connection) bool { return c.GroupID != want })
		}
		list, page, err := paginate(list, *pageNo, *pageSize)
		if err != nil {
			return Result{}, err
		}
		views := make([]connectionView, len(list))
		rows := [][]string{{"NAME", "TYPE", "HOST", "DATABASE", "MODE", "ENV", "ID"}}
		grouped := len(groupNames) > 0
		if grouped {
			rows[0] = append(rows[0], "GROUP")
		}
		for i, c := range list {
			views[i] = view(c)
			views[i].Group = groupNames[c.GroupID]
			row := []string{c.Name, c.TypeID, address(c), shortTail(c.Database, maxDatabaseCell), string(c.Mode), c.Environment, string(c.ID)}
			if grouped {
				row = append(row, groupNames[c.GroupID])
			}
			rows = append(rows, row)
		}
		human := "No connections yet. Create one with `dbview connections create`."
		if len(list) > 0 {
			human = table(rows)
		}
		return Result{Data: views, Human: human + pageNote(page), Page: page}, nil
	})
	return cmd
}

func (a *app) connGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <name-or-id>",
		Short: "Show one connection",
		Args:  cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			c, err := s.Core.ResolveConnection(ctx, args[0])
			if err != nil {
				return Result{}, err
			}
			return Result{Data: view(c), Human: describe(c)}, nil
		}),
	}
}

// address is host:port for a server, or "(file)" for a file database.
func address(c domain.Connection) string {
	if c.Host == "" {
		return "(file)"
	}
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

func describe(c domain.Connection) string {
	saved := "no"
	if c.HasPassword() {
		saved = "yes (in the system keychain)"
	}
	rows := [][]string{
		{"id", string(c.ID)}, {"name", c.Name}, {"type", c.TypeID},
		{"host", address(c)}, {"database", c.Database}, {"user", c.User},
		{"password saved", saved}, {"mode", string(c.Mode)}, {"environment", c.Environment}, {"tls", string(c.TLS)},
	}
	keys := make([]string, 0, len(c.Options))
	for k := range c.Options {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		rows = append(rows, []string{"option " + k, c.Options[k]})
	}
	return table(rows)
}

// connFlags are the flags that describe where a connection goes. Create and test share them.
type connFlags struct {
	typeID, host, db, user, tls, url string
	port                             int
	passwordStdin                    bool
	password                         string
	options                          []string
}

// secretKeyWords mark option names that would hold a secret. Options are stored in the app database
// without protection, so secrets have their own flags and go to the keychain.
var secretKeyWords = []string{"password", "passphrase", "secret"}

// parseOptions turns key=value arguments into connection options.
func parseOptions(list []string) (map[string]string, error) {
	if len(list) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(list))
	for _, kv := range list {
		k, v, ok := strings.Cut(kv, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, errs.Newf(errs.InvalidArgument, "The option %q is not written key=value.", k).WithDetail("field: option")
		}
		if err := checkOptionKey(k); err != nil {
			return nil, err
		}
		if _, dup := out[k]; dup {
			return nil, errs.Newf(errs.InvalidArgument, "The option %s is given twice.", k).WithDetail("field: option")
		}
		out[k] = v
	}
	return out, nil
}

func checkOptionKey(k string) error {
	for _, w := range secretKeyWords {
		if strings.Contains(strings.ToLower(k), w) {
			return errs.Newf(errs.InvalidArgument, "The option %s looks like it holds a secret, and options are not stored as secrets.", k).
				WithDetail("field: option").WithHint("Use --password-stdin or --tunnel-password-stdin for secrets.")
		}
	}
	return nil
}

func (f *connFlags) add(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVar(&f.typeID, "type", "postgres", "database type; see 'dbview types'")
	fl.StringVar(&f.host, "host", "", "server host (not for file databases)")
	fl.IntVar(&f.port, "port", 0, "server port (default: the type's default)")
	fl.StringVar(&f.db, "database", "", "database name, or the file path for a file database such as SQLite")
	fl.StringVar(&f.user, "user", "", "user name")
	fl.StringVar(&f.tls, "tls", string(domain.TLSPrefer), "TLS mode: disable, prefer, require or verify-full")
	fl.StringVar(&f.url, "url", "", "postgres://user@host:5432/db, mysql://..., mariadb://... or sqlite:///path.db; instead of --type/--host/--port/--database/--user/--tls")
	fl.BoolVar(&f.passwordStdin, "password-stdin", false, "read the password from standard input")
	fl.StringVar(&f.password, "password", "", "the password (visible in the process list and shell history; prefer --password-stdin)")
	fl.StringArrayVar(&f.options, "option", nil, "extra setting key=value, repeatable; for example tunnel.kind=ssh, tunnel.ssh.host=bastion.example (see references/commands.md)")
}

// connection builds the connection the flags describe. A URL replaces the individual flags.
func (f *connFlags) connection(cmd *cobra.Command) (domain.Connection, error) {
	opts, err := parseOptions(f.options)
	if err != nil {
		return domain.Connection{}, err
	}
	c := domain.Connection{TypeID: f.typeID, Host: f.host, Port: f.port, Database: f.db, User: f.user, TLS: domain.TLSMode(f.tls), Options: opts}
	if f.url == "" {
		return c, nil
	}
	for _, name := range []string{"type", "host", "port", "database", "user", "tls"} {
		if cmd.Flags().Changed(name) {
			return c, errs.Newf(errs.InvalidArgument, "Use either --url or --%s, not both.", name).WithDetail("field: url")
		}
	}
	p, err := parseConnURL(f.url)
	if err != nil {
		return c, err
	}
	c = domain.Connection{TypeID: p.TypeID, Host: p.Host, Port: p.Port, Database: p.Database, User: p.User, TLS: domain.TLSMode(p.TLS), Options: opts}
	if p.TLS == "" {
		c.TLS = domain.TLSPrefer
	}
	return c, nil
}

// secret returns the password from --password-stdin or --password, or nil when neither is given.
func (f *connFlags) secret(a *app, cmd *cobra.Command) (*domain.Secret, error) {
	switch {
	case f.passwordStdin && cmd.Flags().Changed("password"):
		return nil, errs.New(errs.InvalidArgument, "Use either --password-stdin or --password, not both.")
	case f.passwordStdin:
		pw, err := readSecret(a.env.In)
		if err != nil {
			return nil, err
		}
		return &pw, nil
	case cmd.Flags().Changed("password"):
		_, _ = fmt.Fprintln(a.env.Err, "warning: --password is visible in the process list and the shell history; use --password-stdin.")
		pw := domain.Secret(f.password)
		if pw.Empty() {
			return nil, errs.New(errs.InvalidArgument, "The password is empty.").WithHint("Leave out --password for a connection without a password.")
		}
		return &pw, nil
	}
	return nil, nil
}

func (a *app) connCreateCmd() *cobra.Command {
	var (
		cf              connFlags
		name, mode, env string
		color           string
		dryRun          bool
		tunnelPwStdin   bool
	)
	cmd := &cobra.Command{
		Use:     "create",
		Short:   "Save a new connection",
		Example: "  printf '%s' \"$PGPASSWORD\" | dbview connections create --name pg --type postgres --host 127.0.0.1 --database appdb --user app --password-stdin",
		Long: "Save a new connection. The password is never read from a flag in the documented form: pipe it in with --password-stdin,\n" +
			"for example `printf '%s' \"$PGPASSWORD\" | dbview connections create ... --password-stdin`.\n" +
			"The default mode is read-only. Use --dry-run to check the settings without saving.",
		Args: cobra.NoArgs,
		RunE: a.runCmd(func(ctx context.Context, cmd *cobra.Command, _ []string) (Result, error) {
			c, err := cf.connection(cmd)
			if err != nil {
				return Result{}, err
			}
			c.Name, c.Mode, c.Environment, c.Color = name, domain.AccessMode(mode), env, color
			if tunnelPwStdin && cf.passwordStdin {
				return Result{}, errs.New(errs.InvalidArgument, "Standard input holds one secret: use --password-stdin or --tunnel-password-stdin, not both.").
					WithHint("Create the connection first, then run `connections update <name> --tunnel-password-stdin`.")
			}
			pw, err := cf.secret(a, cmd)
			if err != nil {
				return Result{}, err
			}
			var tunnelPw domain.Secret
			if tunnelPwStdin {
				if tunnelPw, err = readSecret(a.env.In); err != nil {
					return Result{}, err
				}
			}
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			if dryRun {
				prepared, err := s.Connections.Prepare(ctx, c)
				if err != nil {
					return Result{}, err
				}
				return Result{Data: map[string]any{"dryRun": true, "action": "create", "connection": view(prepared)},
					Human: "Would create connection " + prepared.Name + ". Nothing was saved."}, nil
			}
			saved, err := s.Core.SaveConnection(ctx, conn.SaveInput{Connection: c, Password: pw})
			if err != nil {
				return Result{}, err
			}
			if tunnelPwStdin {
				if err := s.Connections.SetTunnelSecret(ctx, saved.ID, tunnelPw); err != nil {
					return Result{}, errs.From(err).WithHint("The connection was saved without its tunnel password; run `connections update " + saved.Name + " --tunnel-password-stdin`.")
				}
			}
			return Result{Data: view(saved), Human: "Saved connection " + saved.Name + " (" + string(saved.ID) + ")"}, nil
		}),
	}
	cf.add(cmd)
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "connection name (required)")
	f.StringVar(&mode, "mode", string(domain.ModeReadOnly), "access mode: read-only, ask or full")
	f.StringVar(&env, "env", "dev", "environment label, for example dev, test or prod")
	f.StringVar(&color, "color", "", "colour name or #RRGGBB")
	f.BoolVar(&dryRun, "dry-run", false, "check the settings and show what would be saved, without saving")
	f.BoolVar(&tunnelPwStdin, "tunnel-password-stdin", false, "read the SSH tunnel password or key passphrase from standard input")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}

func (a *app) connUpdateCmd() *cobra.Command {
	var (
		name, host, db, usr, mode, env, color, tls, group string
		port                                              int
		passwordStdin, clearPassword, yes, dryRun         bool
		tunnelPwStdin, clearTunnelPw                      bool
		options, unsetOptions                             []string
	)
	cmd := &cobra.Command{
		Use:   "update <name-or-id>",
		Short: "Change a saved connection; only the flags you give are changed",
		Long: "Change a saved connection. Flags you leave out keep their value. The password changes only with\n" +
			"--password-stdin (replace) or --clear-password (remove). Moving to a mode that can write needs --yes.",
		Args: cobra.ExactArgs(1),
		RunE: a.runCmd(func(ctx context.Context, cmd *cobra.Command, args []string) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			c, err := s.Core.ResolveConnection(ctx, args[0])
			if err != nil {
				return Result{}, err
			}
			if passwordStdin && clearPassword {
				return Result{}, errs.New(errs.InvalidArgument, "Use either --password-stdin or --clear-password, not both.")
			}
			if tunnelPwStdin && clearTunnelPw {
				return Result{}, errs.New(errs.InvalidArgument, "Use either --tunnel-password-stdin or --clear-tunnel-password, not both.")
			}
			if tunnelPwStdin && passwordStdin {
				return Result{}, errs.New(errs.InvalidArgument, "Standard input holds one secret: use --password-stdin or --tunnel-password-stdin, not both.").
					WithHint("Run the two updates one after the other.")
			}
			newOpts, err := parseOptions(options)
			if err != nil {
				return Result{}, err
			}
			for _, k := range unsetOptions {
				if _, clash := newOpts[k]; clash {
					return Result{}, errs.Newf(errs.InvalidArgument, "The option %s is both set and unset.", k).WithDetail("field: option")
				}
			}
			before := c
			set := cmd.Flags().Changed
			if set("name") {
				c.Name = name
			}
			if set("host") {
				c.Host = host
			}
			if set("port") {
				c.Port = port
			}
			if set("database") {
				c.Database = db
			}
			if set("user") {
				c.User = usr
			}
			if set("mode") {
				c.Mode = domain.AccessMode(mode)
			}
			if set("env") {
				c.Environment = env
			}
			if set("color") {
				c.Color = color
			}
			if set("tls") {
				c.TLS = domain.TLSMode(tls)
			}
			if len(newOpts) > 0 || len(unsetOptions) > 0 {
				merged := make(map[string]string, len(c.Options)+len(newOpts))
				for k, v := range c.Options {
					merged[k] = v
				}
				for _, k := range unsetOptions {
					delete(merged, k)
				}
				for k, v := range newOpts {
					merged[k] = v
				}
				c.Options = merged
			}
			if c.Mode != before.Mode && c.Mode != domain.ModeReadOnly && !yes && !dryRun {
				return Result{}, needsYes(fmt.Sprintf("Changing %q to mode %q, which lets it run statements that change data,", c.Name, c.Mode), "confirm the new mode")
			}
			if dryRun {
				prepared, err := s.Connections.Prepare(ctx, c)
				if err != nil {
					return Result{}, err
				}
				confirm := prepared.Mode != before.Mode && prepared.Mode != domain.ModeReadOnly && !yes
				return Result{Data: map[string]any{"dryRun": true, "action": "update", "connection": view(prepared), "confirmationRequired": confirm},
					Human: "Would update connection " + prepared.Name + ". Nothing was saved."}, nil
			}
			in := conn.SaveInput{Connection: c, ExpectedUpdatedAt: &before.UpdatedAt}
			switch {
			case passwordStdin:
				pw, err := readSecret(a.env.In)
				if err != nil {
					return Result{}, err
				}
				in.Password = &pw
			case clearPassword:
				empty := domain.Secret("")
				in.Password = &empty
			}
			var tunnelPw domain.Secret
			if tunnelPwStdin {
				if tunnelPw, err = readSecret(a.env.In); err != nil {
					return Result{}, err
				}
			}
			saved, err := s.Core.SaveConnection(ctx, in)
			if err != nil {
				return Result{}, err
			}
			if set("group") {
				if err := a.moveToGroup(ctx, s, saved.ID, group); err != nil {
					return Result{}, errs.From(err).WithHint("The other changes were saved; run `connections update " + saved.Name + " --group ...` again.")
				}
				if saved, err = s.Core.ResolveConnection(ctx, string(saved.ID)); err != nil { // the group and position are filled on read
					return Result{}, err
				}
			}
			if tunnelPwStdin || clearTunnelPw {
				if err := s.Connections.SetTunnelSecret(ctx, saved.ID, tunnelPw); err != nil { // an empty secret removes it
					return Result{}, err
				}
			}
			return Result{Data: view(saved), Human: "Updated connection " + saved.Name + " (" + string(saved.ID) + ")"}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "new name")
	f.StringVar(&host, "host", "", "server host")
	f.IntVar(&port, "port", 0, "server port")
	f.StringVar(&db, "database", "", "database name")
	f.StringVar(&usr, "user", "", "user name")
	f.StringVar(&mode, "mode", "", "access mode: read-only, ask or full")
	f.StringVar(&env, "env", "", "environment label")
	f.StringVar(&color, "color", "", "colour name or #RRGGBB")
	f.StringVar(&tls, "tls", "", "TLS mode: disable, prefer, require or verify-full")
	f.StringVar(&group, "group", "", "move to this group (name or id); an empty value takes it out of its group")
	f.BoolVar(&passwordStdin, "password-stdin", false, "replace the password with the one on standard input")
	f.BoolVar(&clearPassword, "clear-password", false, "remove the saved password")
	f.StringArrayVar(&options, "option", nil, "set an extra setting key=value, repeatable (tunnel.* and credential.* options, see references/commands.md)")
	f.StringArrayVar(&unsetOptions, "unset-option", nil, "remove an extra setting by key, repeatable")
	f.BoolVar(&tunnelPwStdin, "tunnel-password-stdin", false, "replace the SSH tunnel password or key passphrase with the one on standard input")
	f.BoolVar(&clearTunnelPw, "clear-tunnel-password", false, "remove the saved tunnel password")
	f.BoolVar(&yes, "yes", false, "confirm a change to a mode that can write")
	f.BoolVar(&dryRun, "dry-run", false, "check the change and show the result, without saving")
	return cmd
}

// moveToGroup puts a connection at the end of a group; an empty ref ungroups it.
func (a *app) moveToGroup(ctx context.Context, s *Services, id domain.ConnectionID, ref string) error {
	var gid domain.GroupID
	if ref != "" {
		g, err := s.Connections.ResolveGroup(ctx, ref)
		if err != nil {
			return err
		}
		gid = g.ID
	}
	return s.Connections.MoveItems(ctx, conn.MoveRequest{IDs: []string{string(id)}, GroupID: gid})
}

// readSecret reads one secret from r and drops a single trailing newline.
func readSecret(r io.Reader) (domain.Secret, error) {
	if r == nil {
		return "", errs.New(errs.InvalidArgument, "There is no standard input to read the password from.")
	}
	b, err := io.ReadAll(io.LimitReader(r, 64*1024))
	if err != nil {
		return "", errs.Wrap(errs.InvalidArgument, "Could not read the password from standard input.", err)
	}
	pw := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	if pw == "" {
		return "", errs.New(errs.InvalidArgument, "The password on standard input is empty.").
			WithHint("Leave out --password-stdin for a connection without a password.")
	}
	return domain.Secret(pw), nil
}

func (a *app) connDeleteCmd() *cobra.Command {
	var yes, dryRun bool
	cmd := &cobra.Command{
		Use:     "delete <name-or-id>",
		Short:   "Delete a saved connection and its saved password",
		Example: "  dbview connections delete pg --dry-run\n  dbview connections delete pg --yes",
		Args:    cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			c, err := s.Core.ResolveConnection(ctx, args[0])
			if err != nil {
				return Result{}, err
			}
			if dryRun {
				return Result{Data: map[string]any{"dryRun": true, "action": "delete", "connection": view(c), "confirmationRequired": !yes},
					Human: "Would delete connection " + c.Name + " and its saved password. Nothing was changed."}, nil
			}
			if !yes {
				return Result{}, needsYes(fmt.Sprintf("Deleting %q", c.Name), "delete the connection")
			}
			if err := s.Core.DeleteConnection(ctx, c.ID); err != nil {
				return Result{}, err
			}
			return Result{Data: map[string]string{"deleted": string(c.ID)}, Human: "Deleted connection " + c.Name}, nil
		}),
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm the deletion")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be deleted without deleting")
	return cmd
}

func (a *app) connTestCmd() *cobra.Command {
	var cf connFlags
	cmd := &cobra.Command{
		Use:     "test [name-or-id]",
		Short:   "Check that a connection works, step by step",
		Example: "  dbview connections test pg\n  printf '%s' \"$PGPASSWORD\" | dbview connections test --type postgres --host 127.0.0.1 --database appdb --user app --password-stdin",
		Long: "Test a saved connection by name or id, or test settings that are not saved with --type, --host and the other\n" +
			"connection flags (or --url). The password of an unsaved test comes from --password-stdin and is never stored.",
		Args: cobra.MaximumNArgs(1),
		RunE: a.runCmd(func(ctx context.Context, cmd *cobra.Command, args []string) (Result, error) {
			flagged := false
			for _, n := range []string{"type", "host", "port", "database", "user", "tls", "url", "password-stdin", "password"} {
				flagged = flagged || cmd.Flags().Changed(n)
			}
			switch {
			case len(args) == 1 && flagged:
				return Result{}, errs.New(errs.InvalidArgument, "Give either a saved connection or connection flags, not both.")
			case len(args) == 0 && !flagged:
				return Result{}, errs.New(errs.InvalidArgument, "Give a saved connection, or the settings to test (--host, --url ...).").
					WithHint("Run `dbview connections list` to see the saved connections.")
			}
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			var rep conn.TestReport
			if len(args) == 1 {
				c, err := s.Core.ResolveConnection(ctx, args[0])
				if err != nil {
					return Result{}, err
				}
				if rep, err = s.Core.TestConnection(ctx, c); err != nil {
					return Result{}, err
				}
			} else {
				c, err := cf.connection(cmd)
				if err != nil {
					return Result{}, err
				}
				c.Name = "(unsaved)"
				pw, err := cf.secret(a, cmd)
				if err != nil {
					return Result{}, err
				}
				var secret domain.Secret
				if pw != nil {
					secret = *pw
				}
				if rep, err = s.Connections.TestDraft(ctx, c, secret); err != nil {
					return Result{}, err
				}
			}
			if !rep.OK {
				return Result{}, withData{err: rep.Failure, data: rep}
			}
			rows := [][]string{{"STEP", "RESULT", "MS", "DETAIL"}}
			for _, st := range rep.Steps {
				result := "ok"
				if !st.OK {
					result = "failed"
				}
				rows = append(rows, []string{st.Name, result, strconv.FormatInt(st.DurationMs, 10), st.Message})
			}
			return Result{Data: rep, Human: table(rows)}, nil
		}),
	}
	cf.add(cmd)
	return cmd
}

func (a *app) connExportCmd() *cobra.Command {
	var file string
	var force bool
	cmd := &cobra.Command{
		Use:   "export [name-or-id...]",
		Short: "Write connections to a file, without passwords",
		Long: "Write the named connections (all when none are named) as JSON. Passwords and ids are never included.\n" +
			"Without --file the JSON goes to standard output.",
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			f, err := s.Connections.Export(ctx, args)
			if err != nil {
				return Result{}, err
			}
			var buf strings.Builder
			enc := json.NewEncoder(&buf)
			enc.SetIndent("", "  ")
			enc.SetEscapeHTML(false)
			if err := enc.Encode(f); err != nil {
				return Result{}, errs.Wrap(errs.Internal, "Could not write the connection file.", err)
			}
			if file == "" {
				return Result{Data: f, Human: strings.TrimRight(buf.String(), "\n")}, nil
			}
			flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
			if force {
				flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
			}
			out, err := os.OpenFile(file, flags, 0o600) //nolint:gosec // the user names the file on purpose
			if err != nil {
				e := errs.Wrap(errs.InvalidArgument, "Could not create the file.", err).WithDetail(file)
				if os.IsExist(err) {
					e = e.WithHint("Use --force to replace it.")
				}
				return Result{}, e
			}
			_, werr := out.WriteString(buf.String())
			if cerr := out.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				return Result{}, errs.Wrap(errs.Internal, "Could not write the file.", werr).WithDetail(file)
			}
			return Result{Data: map[string]any{"file": file, "connections": len(f.Connections)},
				Human: fmt.Sprintf("Wrote %d connection(s) to %s. Passwords are not included.", len(f.Connections), file)}, nil
		}),
	}
	cmd.Flags().StringVar(&file, "file", "", "write to this file instead of standard output")
	cmd.Flags().BoolVar(&force, "force", false, "replace the file if it exists")
	return cmd
}

func (a *app) connImportCmd() *cobra.Command {
	var file, onConflict string
	var dryRun, yes bool
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Add connections from a file written by `connections export`",
		Long: "Add the connections of a file. Imported connections have no password: set one afterwards with\n" +
			"`connections update <name> --password-stdin`. A file that brings in a connection that can write needs --yes.\n" +
			"--on-conflict says what to do with a name that exists: skip (default), rename or replace.",
		Args: cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			if file == "" {
				return Result{}, errs.New(errs.InvalidArgument, "Give the file with --file (- for standard input).")
			}
			data, err := a.readFile(file, conn.MaxImportFile)
			if err != nil {
				return Result{}, err
			}
			parsed, err := conn.ParseExport(data)
			if err != nil {
				return Result{}, err
			}
			s, err := a.svc(ctx)
			if err != nil {
				return Result{}, err
			}
			rep, err := s.Connections.Import(ctx, parsed, conn.ImportOptions{OnConflict: conn.OnConflict(onConflict), DryRun: true})
			if err != nil {
				return Result{}, err
			}
			if !dryRun {
				for _, it := range rep.Items {
					if it.Writes && it.Action != "skipped" && it.Action != "invalid" && !yes {
						return Result{}, needsYes("Importing "+strconv.Quote(it.Name)+", which can change data,", "import it")
					}
				}
				if rep, err = s.Connections.Import(ctx, parsed, conn.ImportOptions{OnConflict: conn.OnConflict(onConflict)}); err != nil {
					return Result{}, err
				}
			}
			rows := [][]string{{"NAME", "RESULT", "DETAIL"}}
			for _, it := range rep.Items {
				detail := it.Reason
				if it.As != "" {
					detail = "as " + it.As
				}
				rows = append(rows, []string{it.Name, it.Action, detail})
			}
			human := table(rows)
			if dryRun {
				human += "\nNothing was changed (dry run)."
			}
			return Result{Data: rep, Human: human}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&file, "file", "", "the connection file (- for standard input)")
	f.StringVar(&onConflict, "on-conflict", "skip", "for a name that exists: skip, rename or replace")
	f.BoolVar(&dryRun, "dry-run", false, "show what would happen without saving")
	f.BoolVar(&yes, "yes", false, "confirm importing connections that can change data")
	return cmd
}

// readFile reads a file, or standard input for "-", up to limit bytes.
func (a *app) readFile(path string, limit int64) ([]byte, error) {
	r := io.Reader(a.env.In)
	if path != "-" {
		f, err := os.Open(path) //nolint:gosec // the user names the file on purpose
		if err != nil {
			return nil, errs.Wrap(errs.InvalidArgument, "Could not open the file.", err).WithDetail(path)
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	if r == nil {
		return nil, errs.New(errs.InvalidArgument, "There is no standard input to read.")
	}
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, errs.Wrap(errs.InvalidArgument, "Could not read the file.", err)
	}
	if int64(len(b)) > limit {
		return nil, errs.New(errs.InvalidArgument, "The file is too large.").WithDetail(path)
	}
	return b, nil
}
