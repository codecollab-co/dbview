package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

func init() { registerGroup((*app).aiCmd) }

func (a *app) aiSvc(ctx context.Context) (*ai.Service, error) {
	s, err := a.svc(ctx)
	if err != nil {
		return nil, err
	}
	if s.AI == nil {
		return nil, errs.New(errs.Internal, "This build of the CLI has no AI service.")
	}
	return s.AI, nil
}

func (a *app) aiCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "ai", Short: "Ask a model about your databases (bring your own key)"}
	providers := &cobra.Command{Use: "providers", Short: "Manage AI providers"}
	providers.AddCommand(a.aiProvidersListCmd(), a.aiProvidersAddCmd(), a.aiProvidersTestCmd(), a.aiProvidersDeleteCmd())
	cmd.AddCommand(providers, a.aiAskCmd())
	return cmd
}

// findProvider resolves a provider by name or id.
func findProvider(ctx context.Context, s *ai.Service, ref string) (ai.ProviderConfig, error) {
	list, err := s.ListProviders(ctx)
	if err != nil {
		return ai.ProviderConfig{}, err
	}
	for _, p := range list {
		if p.ID == ref || strings.EqualFold(p.Name, ref) {
			return p, nil
		}
	}
	return ai.ProviderConfig{}, errs.Newf(errs.NotFound, "No AI provider is called %q.", ref).
		WithHint("List them with `dbview ai providers list`.")
}

func (a *app) aiProvidersListCmd() *cobra.Command {
	return &cobra.Command{
		Use: "list", Short: "List AI providers (keys are never shown)", Args: cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			s, err := a.aiSvc(ctx)
			if err != nil {
				return Result{}, err
			}
			list, err := s.ListProviders(ctx)
			if err != nil {
				return Result{}, err
			}
			if len(list) == 0 {
				return Result{Data: list, Human: "No AI providers yet. Add one with `dbview ai providers add`."}, nil
			}
			rows := [][]string{{"NAME", "KIND", "MODEL", "KEY", "LOCAL", "BASE URL", "ID"}}
			for _, p := range list {
				key := "no"
				if p.HasKey {
					key = "saved"
				}
				rows = append(rows, []string{p.Name, string(p.Kind), p.DefaultModel, key, fmt.Sprint(p.IsLocal), p.BaseURL, p.ID})
			}
			return Result{Data: list, Human: table(rows)}, nil
		}),
	}
}

func (a *app) aiProvidersAddCmd() *cobra.Command {
	var (
		kind, name, baseURL, model, keyEnv string
		keyStdin, local                    bool
		effort                             string
	)
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add an AI provider",
		Long: "Add a provider. The API key is never an argument: read it from an environment variable (--key-env NAME)\n" +
			"or from standard input (--key-stdin). It is stored in the system keychain and cannot be read back.",
		Args: cobra.NoArgs,
		RunE: a.run(func(ctx context.Context) (Result, error) {
			key, err := a.readKey(keyEnv, keyStdin)
			if err != nil {
				return Result{}, err
			}
			s, err := a.aiSvc(ctx)
			if err != nil {
				return Result{}, err
			}
			p, err := s.SaveProvider(ctx, ai.SaveProviderInput{
				Config: ai.ProviderConfig{
					Kind: ai.ProviderKind(kind), Name: name, BaseURL: baseURL, DefaultModel: model, IsLocal: local,
					Options: ai.Options{Effort: ai.Effort(effort)},
				},
				APIKey: key,
			})
			if err != nil {
				return Result{}, err
			}
			return Result{Data: p, Human: fmt.Sprintf("Saved provider %q (%s). Check it with `dbview ai providers test %s`.", p.Name, p.Kind, p.Name)}, nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&kind, "kind", "anthropic", "anthropic, openai-compatible or gemini")
	f.StringVar(&name, "name", "", "a name for this provider")
	f.StringVar(&baseURL, "base-url", "", "server URL (required for openai-compatible, for example http://localhost:11434/v1)")
	f.StringVar(&model, "model", "", "default model (Claude default: "+ai.DefaultAnthropicModel+")")
	f.StringVar(&keyEnv, "key-env", "", "name of an environment variable that holds the API key")
	f.BoolVar(&keyStdin, "key-stdin", false, "read the API key from standard input")
	f.BoolVar(&local, "local", false, "the server runs on this machine (prompts never leave it)")
	f.StringVar(&effort, "effort", "", "Claude thinking effort: low, medium, high, xhigh or max")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}

// readKey reads an API key from the named environment variable or standard input.
func (a *app) readKey(envName string, stdin bool) (domain.Secret, error) {
	switch {
	case envName != "" && stdin:
		return "", errs.New(errs.InvalidArgument, "Use either --key-env or --key-stdin, not both.")
	case envName != "":
		v := os.Getenv(envName)
		if v == "" {
			return "", errs.Newf(errs.InvalidArgument, "The environment variable %s is empty or not set.", envName)
		}
		return domain.Secret(strings.TrimSpace(v)), nil
	case stdin:
		if a.env.In == nil {
			return "", errs.New(errs.InvalidArgument, "There is no standard input to read the key from.")
		}
		b, err := io.ReadAll(io.LimitReader(a.env.In, 4096))
		if err != nil {
			return "", errs.Wrap(errs.InvalidArgument, "Could not read the key from standard input.", err)
		}
		return domain.Secret(strings.TrimSpace(string(b))), nil
	}
	return "", nil
}

func (a *app) aiProvidersTestCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "test <provider>", Short: "Check a provider's key, URL and model", Args: cobra.ExactArgs(1)}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return a.run(func(ctx context.Context) (Result, error) {
			s, err := a.aiSvc(ctx)
			if err != nil {
				return Result{}, err
			}
			p, err := findProvider(ctx, s, args[0])
			if err != nil {
				return Result{}, err
			}
			res, err := s.TestProvider(ctx, p.ID)
			if err != nil {
				return Result{}, err
			}
			if !res.OK {
				return Result{}, withData{err: errs.New(errs.AIProviderError, res.Message), data: res}
			}
			return Result{Data: res, Human: res.Message}, nil
		})(cmd, args)
	}
	return cmd
}

func (a *app) aiProvidersDeleteCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "delete <provider>", Short: "Delete a provider and its saved key", Args: cobra.ExactArgs(1)}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return a.run(func(ctx context.Context) (Result, error) {
			s, err := a.aiSvc(ctx)
			if err != nil {
				return Result{}, err
			}
			p, err := findProvider(ctx, s, args[0])
			if err != nil {
				return Result{}, err
			}
			if err := s.DeleteProvider(ctx, p.ID); err != nil {
				return Result{}, err
			}
			return Result{Data: map[string]string{"deleted": p.ID}, Human: fmt.Sprintf("Deleted provider %q and its key.", p.Name)}, nil
		})(cmd, args)
	}
	return cmd
}

func (a *app) aiAskCmd() *cobra.Command {
	var (
		providerRef, model, connection, intent, editorSQL, lastError, effort, preset string
		tables                                                                       []string
		agent                                                                        bool
	)
	cmd := &cobra.Command{
		Use:   "ask <question>",
		Short: "Ask a model for SQL, an explanation, a fix or a chart",
		Long: "Send one question to your own model. Intents: text_to_sql, explain_sql, optimize_sql, fix_error, rewrite_sql,\n" +
			"free_chat, make_chart. SQL in the answer is a proposal: nothing runs unless --agent is given, and then every\n" +
			"statement goes through the Guard as an agent. Agent writes need an approval that the CLI cannot give, so they are refused.",
		Args: cobra.ExactArgs(1),
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return a.run(func(ctx context.Context) (Result, error) {
			s, err := a.aiSvc(ctx)
			if err != nil {
				return Result{}, err
			}
			p, err := findProvider(ctx, s, providerRef)
			if err != nil {
				return Result{}, err
			}
			mode := ai.ModeChat
			if agent {
				mode = ai.ModeAgent
			}
			var presetID string
			if preset != "" {
				presets, err := s.ListPresets(ctx)
				if err != nil {
					return Result{}, err
				}
				for _, pr := range presets {
					if pr.ID == preset || strings.EqualFold(pr.Name, preset) {
						presetID = pr.ID
					}
				}
				if presetID == "" {
					return Result{}, errs.Newf(errs.NotFound, "No preset is called %q.", preset)
				}
			}
			sink := a.aiSink()
			res, err := s.Ask(ctx, ai.SendRequest{
				ProviderID: p.ID, Model: model, Effort: ai.Effort(effort), Connection: connection, Intent: ai.Intent(intent),
				Text: args[0], Tables: tables, EditorSQL: editorSQL, LastError: lastError, Mode: mode, PresetID: presetID,
			}, sink)
			if err != nil {
				return Result{}, err
			}
			human := ""
			if a.asJSON {
				human = res.Text
			} else {
				_, _ = fmt.Fprintln(a.env.Out)
				_, _ = fmt.Fprintf(a.env.Err, "stop: %s, tokens in/out: %d/%d\n", res.StopReason, res.Usage.InputTokens, res.Usage.OutputTokens)
			}
			return Result{Data: res, Human: human}, nil
		})(cmd, args)
	}
	f := cmd.Flags()
	f.StringVar(&providerRef, "provider", "", "provider name or id (see 'ai providers list')")
	f.StringVar(&model, "model", "", "model (default: the provider's default)")
	f.StringVar(&connection, "connection", "", "connection name or id whose schema is sent")
	f.StringVar(&intent, "intent", "free_chat", "text_to_sql, explain_sql, optimize_sql, fix_error, rewrite_sql, free_chat or make_chart")
	f.StringSliceVar(&tables, "table", nil, "pin a table to the question (up to 8, repeatable)")
	f.StringVar(&editorSQL, "sql", "", "SQL to explain, optimise, fix or rewrite")
	f.StringVar(&lastError, "error", "", "the database error to fix")
	f.StringVar(&effort, "effort", "", "Claude thinking effort: low, medium, high, xhigh or max")
	f.StringVar(&preset, "preset", "", "preset name or id")
	f.BoolVar(&agent, "agent", false, "let the model look at the schema and run read-only queries (needs --connection)")
	_ = cmd.MarkFlagRequired("provider")
	return cmd
}

// aiSink prints live output: answer text to stdout, tool activity to stderr.
// With --json nothing is streamed; the final envelope carries the result.
func (a *app) aiSink() func(ai.Update) {
	if a.asJSON {
		return nil
	}
	return func(u ai.Update) {
		switch u.Type {
		case "token":
			if u.Kind == "text" {
				_, _ = io.WriteString(a.env.Out, u.Text)
			}
		case "toolcall":
			if u.State == "running" {
				_, _ = fmt.Fprintf(a.env.Err, "tool: %s %s\n", u.Tool, u.Input)
			}
		case "pending":
			_, _ = fmt.Fprintf(a.env.Err, "needs approval: %s\n", u.SQL)
		}
	}
}
