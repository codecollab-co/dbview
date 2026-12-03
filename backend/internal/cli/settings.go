package cli

import (
	"context"
	"strings"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/settings"
)

func (a *app) settingsSvc(ctx context.Context) (*settings.Service, error) {
	s, err := a.svc(ctx)
	if err != nil {
		return nil, err
	}
	if s.Settings == nil {
		return nil, errs.New(errs.Internal, "This build of the CLI has no settings store.")
	}
	return s.Settings, nil
}

// proxyPassword is the one setting that is not in the settings table: it is kept in the system keychain.
const proxyPassword = "proxy.password"

// proxyPasswordEntry shows whether a proxy password is kept, never the password.
func (a *app) proxyPasswordEntry(ctx context.Context) (settings.Entry, error) {
	s, err := a.svc(ctx)
	if err != nil {
		return settings.Entry{}, err
	}
	if s.Proxy == nil {
		return settings.Entry{}, errs.New(errs.Internal, "This build of the CLI has no proxy settings.")
	}
	has, err := s.Proxy.HasPassword()
	if err != nil {
		return settings.Entry{}, errs.Wrap(errs.SecretUnavailable, "The proxy password cannot be read from the keychain.", err)
	}
	e := settings.Entry{Key: settings.Key{Name: proxyPassword, Kind: "secret", Group: "proxy", Title: "Proxy password",
		Description: "Password for the proxy user, kept in the system keychain and never shown. Set it with: printf '%s' \"$PASSWORD\" | dbview settings set proxy.password -"},
		Source: "default"}
	if has {
		e.Value, e.Source = "(stored)", "keychain"
	}
	return e, nil
}

func settingsTable(list []settings.Entry) string {
	rows := [][]string{{"KEY", "VALUE", "SOURCE", "DESCRIPTION"}}
	for _, e := range list {
		rows = append(rows, []string{e.Name, e.Value, e.Source, e.Description})
	}
	return table(rows)
}

func (a *app) settingsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "settings", Short: "Read and change DBView settings"}
	get := &cobra.Command{
		Use:   "get [key]",
		Short: "Show one setting, or all of them",
		Args:  cobra.MaximumNArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.settingsSvc(ctx)
			if err != nil {
				return Result{}, err
			}
			if len(args) == 0 {
				list, err := s.List(ctx)
				if err != nil {
					return Result{}, err
				}
				if pw, err := a.proxyPasswordEntry(ctx); err == nil { // a build without proxy settings just has no such row
					list = append(list, pw)
				}
				return Result{Data: list, Human: settingsTable(list)}, nil
			}
			if args[0] == proxyPassword {
				e, err := a.proxyPasswordEntry(ctx)
				if err != nil {
					return Result{}, err
				}
				return Result{Data: e, Human: orDefault(e.Value, "(not set)")}, nil
			}
			e, err := s.Get(ctx, args[0])
			if err != nil {
				return Result{}, err
			}
			return Result{Data: e, Human: e.Value}, nil
		}),
	}
	set := &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Change a setting",
		Args:  cobra.ExactArgs(2),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.settingsSvc(ctx)
			if err != nil {
				return Result{}, err
			}
			if args[0] == proxyPassword {
				return a.setProxyPassword(ctx, args[1])
			}
			e, err := s.Set(ctx, args[0], args[1])
			if err != nil {
				return Result{}, err
			}
			return Result{Data: e, Human: e.Name + " = " + e.Value}, nil
		}),
	}
	unset := &cobra.Command{
		Use:   "unset <key>",
		Short: "Go back to the default of a setting",
		Args:  cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			s, err := a.settingsSvc(ctx)
			if err != nil {
				return Result{}, err
			}
			if args[0] == proxyPassword {
				return a.clearProxyPassword(ctx)
			}
			e, err := s.Unset(ctx, args[0])
			if err != nil {
				return Result{}, err
			}
			return Result{Data: e, Human: e.Name + " = " + e.Value + " (default)"}, nil
		}),
	}
	cmd.AddCommand(get, set, unset)
	names := make([]string, len(settings.Keys))
	for i, k := range settings.Keys {
		names[i] = k.Name
	}
	cmd.Long = "Settings are kept in the DBView data folder. The keys are: " + strings.Join(names, ", ") + ", and proxy.password (kept in the system keychain; pipe it in with `settings set proxy.password -`)."
	return cmd
}

// setProxyPassword stores the password read from standard input. A value on the command line would end up in the
// process list and the shell history, so only "-" is accepted.
func (a *app) setProxyPassword(ctx context.Context, value string) (Result, error) {
	if value != "-" {
		return Result{}, errs.New(errs.InvalidArgument, "The proxy password is read from standard input, not from the command line.").
			WithDetail("field: " + proxyPassword).WithHint("Run: printf '%s' \"$PASSWORD\" | dbview settings set proxy.password -")
	}
	pw, err := readSecret(a.env.In)
	if err != nil {
		return Result{}, errs.From(err).WithHint("Pipe the password in: printf '%s' \"$PASSWORD\" | dbview settings set proxy.password -")
	}
	s, err := a.svc(ctx)
	if err != nil {
		return Result{}, err
	}
	if s.Proxy == nil {
		return Result{}, errs.New(errs.Internal, "This build of the CLI has no proxy settings.")
	}
	if err := s.Proxy.SetPassword(pw); err != nil {
		return Result{}, err
	}
	e, err := a.proxyPasswordEntry(ctx)
	return Result{Data: e, Human: proxyPassword + " = " + e.Value}, err
}

func (a *app) clearProxyPassword(ctx context.Context) (Result, error) {
	s, err := a.svc(ctx)
	if err != nil {
		return Result{}, err
	}
	if s.Proxy == nil {
		return Result{}, errs.New(errs.Internal, "This build of the CLI has no proxy settings.")
	}
	if err := s.Proxy.ClearPassword(); err != nil {
		return Result{}, err
	}
	e, err := a.proxyPasswordEntry(ctx)
	return Result{Data: e, Human: proxyPassword + " removed"}, err
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
