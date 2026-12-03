package cli

import (
	"context"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/netproxy"
)

func init() { registerGroup((*app).proxyCmd) }

func (a *app) proxyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "proxy",
		Short: "Check the network proxy DBView uses for driver downloads and AI providers",
		Long: "The proxy is set with `dbview settings set proxy.mode manual`, proxy.host, proxy.port, proxy.user and proxy.bypass; the\n" +
			"password is piped in with `settings set proxy.password -` and kept in the system keychain. Database connections do not\n" +
			"use the proxy (SSH and cloud tunnels are set per connection).",
	}
	cmd.AddCommand(a.proxyTestCmd())
	return cmd
}

func (a *app) proxyService(ctx context.Context) (*netproxy.Service, error) {
	s, err := a.svc(ctx)
	if err != nil {
		return nil, err
	}
	if s.Proxy == nil {
		return nil, errs.New(errs.Internal, "This build of the CLI has no proxy settings.")
	}
	return s.Proxy, nil
}

// proxyFailure is the error of a test that did not get through.
func proxyFailure(r netproxy.Result) error {
	code := errs.ConnFailed
	hint := "Check the proxy settings with `dbview settings get`, then run `dbview proxy test` again."
	switch r.Stage {
	case netproxy.StageProxyAuth:
		code = errs.AuthFailed
		hint = "Set the user with `dbview settings set proxy.user <name>` and pipe the password into `dbview settings set proxy.password -`."
	case netproxy.StageProxyUnreachable:
		hint = "Check proxy.host and proxy.port, or set proxy.mode to off to go direct."
	}
	return errs.New(code, r.Message).WithHint(hint)
}

func (a *app) proxyTestCmd() *cobra.Command {
	var (
		target, mode, host, user, bypass string
		port                             int
		passwordStdin                    bool
	)
	var cmd *cobra.Command
	cmd = &cobra.Command{ // declared first: RunE reads which flags were given
		Use:   "test",
		Short: "Send one request through the proxy and say how far it got",
		Long: "Sends one HEAD request to the target (default: Maven Central, where driver jars come from) with the saved proxy\n" +
			"settings and reports whether the proxy was reached, whether it accepted the user and password, and whether the\n" +
			"target answered. The flags try other values for this one run; nothing is saved.",
		Example: "  dbview proxy test\n  dbview proxy test --mode manual --host proxy.corp.example --port 3128 --user alice --password-stdin --json",
		Args:    cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			p, err := a.proxyService(ctx)
			if err != nil {
				return Result{}, err
			}
			var u netproxy.Update
			fl := cmd.Flags()
			if fl.Changed("mode") {
				m := netproxy.Mode(mode)
				u.Mode = &m
			}
			if fl.Changed("host") {
				u.Host = &host
			}
			if fl.Changed("port") {
				u.Port = &port
			}
			if fl.Changed("user") {
				u.User = &user
			}
			if fl.Changed("bypass") {
				u.Bypass = &bypass
			}
			if passwordStdin {
				pw, err := readSecret(a.env.In)
				if err != nil {
					return Result{}, err
				}
				u.Password = &pw
			}
			cfg, err := p.Merge(ctx, u)
			if err != nil {
				return Result{}, err
			}
			res, err := netproxy.Tester{Now: a.env.Now}.Test(ctx, cfg, target)
			if err != nil {
				return Result{}, err
			}
			if !res.OK {
				return Result{}, withData{err: proxyFailure(res), data: res}
			}
			rows := [][]string{{"RESULT", "ok"}, {"MODE", string(res.Mode)}, {"PROXY", orDefault(res.Proxy, "-")}, {"VIA PROXY", strconv.FormatBool(res.ViaProxy)},
				{"TARGET", res.Target}, {"STATUS", strconv.Itoa(res.Status)}, {"MS", strconv.FormatInt(res.DurationMs, 10)}}
			return Result{Data: res, Human: res.Message + "\n\n" + table(rows)}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&target, "target", "", "the address to reach (default "+netproxy.DefaultTarget+")")
	f.StringVar(&mode, "mode", "", "try this proxy mode: off, system or manual")
	f.StringVar(&host, "host", "", "try this proxy host")
	f.IntVar(&port, "port", 0, "try this proxy port")
	f.StringVar(&user, "user", "", "try this proxy user")
	f.StringVar(&bypass, "bypass", "", "try this list of hosts that skip the proxy, separated by commas")
	f.BoolVar(&passwordStdin, "password-stdin", false, "read the proxy password to try from standard input")
	return cmd
}
