package ai

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/core/query"
)

// ProviderFactory builds a Provider from a saved config and its key.
type ProviderFactory func(c ProviderConfig, key domain.Secret) (Provider, error)

// Deps are the ports a Service needs. Approver and Policies may be nil.
type Deps struct {
	Repo     Repository
	Secrets  Secrets
	Schema   SchemaReader
	Runner   SQLRunner
	Conns    Connections
	Policies PolicySource // nil: agents may only read
	Approver Approver     // nil: agent writes are refused, not queued
	IDs      domain.IDGenerator
	Now      func() time.Time
	// Factory defaults to NewProvider; tests point it at fake servers.
	Factory ProviderFactory
	Limits  AgentLimits
}

// AgentLimits bound one agent run.
type AgentLimits struct {
	MaxTurns    int
	TokenBudget int
	Tools       ToolLimits
}

// Service is AIService: providers, presets, chats, intents and the agent.
type Service struct {
	Deps
	mu      sync.Mutex
	running map[string]context.CancelFunc
}

// New returns a Service.
func New(d Deps) *Service {
	if d.Factory == nil {
		d.Factory = NewProvider
	}
	return &Service{Deps: d, running: map[string]context.CancelFunc{}}
}

func providerSecretRef(id string) string { return "ai/provider/" + id }

// SaveProviderInput is a provider to save. APIKey is write-only: empty keeps
// the stored key, ClearKey removes it. The key is never read back.
type SaveProviderInput struct {
	Config   ProviderConfig
	APIKey   domain.Secret
	ClearKey bool
}

// SaveProvider validates and stores a provider and its key.
func (s *Service) SaveProvider(ctx context.Context, in SaveProviderInput) (ProviderConfig, error) {
	c := in.Config
	if err := c.Validate(); err != nil {
		return ProviderConfig{}, err
	}
	if c.ID == "" {
		c.ID = s.IDs.New()
	} else if old, err := s.Repo.GetProvider(ctx, c.ID); err == nil {
		c.SecretRef = old.SecretRef
	} else if errs.CodeOf(err) != errs.NotFound {
		return ProviderConfig{}, err
	}
	c.IsLocal = c.IsLocal || LooksLocal(c.BaseURL)
	if c.Kind == KindAnthropic && c.DefaultModel == "" {
		c.DefaultModel = DefaultAnthropicModel
	}
	switch {
	case !in.APIKey.Empty():
		ref := providerSecretRef(c.ID)
		if err := s.Secrets.Set(ref, in.APIKey); err != nil {
			return ProviderConfig{}, errs.Wrap(errs.SecretUnavailable, "Could not save the API key in the keychain.", err)
		}
		c.SecretRef = ref
	case in.ClearKey && c.SecretRef != "":
		if err := s.Secrets.Delete(c.SecretRef); err != nil {
			return ProviderConfig{}, errs.Wrap(errs.SecretUnavailable, "Could not remove the API key from the keychain.", err)
		}
		c.SecretRef = ""
	}
	c.HasKey = c.SecretRef != ""
	c.UpdatedAt = s.Now().UTC()
	if err := s.Repo.SaveProvider(ctx, c); err != nil {
		return ProviderConfig{}, err
	}
	return c, nil
}

// ListProviders lists saved providers. They carry HasKey, never a key.
func (s *Service) ListProviders(ctx context.Context) ([]ProviderConfig, error) {
	return s.Repo.ListProviders(ctx)
}

// DeleteProvider removes a provider and its key. A missing id is fine.
func (s *Service) DeleteProvider(ctx context.Context, id string) error {
	c, err := s.Repo.GetProvider(ctx, id)
	if errs.CodeOf(err) == errs.NotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if c.SecretRef != "" {
		if err := s.Secrets.Delete(c.SecretRef); err != nil {
			return errs.Wrap(errs.SecretUnavailable, "Could not remove the API key from the keychain.", err)
		}
	}
	return s.Repo.DeleteProvider(ctx, id)
}

// provider loads a config and builds its Provider.
func (s *Service) provider(ctx context.Context, id string) (ProviderConfig, Provider, error) {
	c, err := s.Repo.GetProvider(ctx, id)
	if err != nil {
		return c, nil, err
	}
	var key domain.Secret
	if c.SecretRef != "" {
		if key, err = s.Secrets.Get(c.SecretRef); err != nil {
			return c, nil, errs.Wrap(errs.SecretUnavailable, "Could not read the API key from the keychain.", err)
		}
	}
	p, err := s.Factory(c, key)
	return c, p, err
}

// TestResult is the outcome of TestProvider.
type TestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	Models  int    `json:"models,omitempty"`
}

// TestProvider checks the key, URL and model with a short call. It never
// returns the provider's error as a Go error: a failed test is data.
func (s *Service) TestProvider(ctx context.Context, id string) (TestResult, error) {
	c, p, err := s.provider(ctx, id)
	if err != nil {
		if code := errs.CodeOf(err); code == errs.NotFound || code == errs.SecretUnavailable {
			return TestResult{}, err
		}
		return TestResult{Message: errs.From(err).Message}, nil
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	models, err := p.ListModels(tctx)
	if err == nil {
		return TestResult{OK: true, Message: fmt.Sprintf("Connected. %d models available.", len(models)), Models: len(models)}, nil
	}
	// Some servers (Azure OpenAI, small proxies) have no model list; a tiny call proves the setup instead.
	if c.DefaultModel != "" && errs.CodeOf(err) != errs.AIRateLimited && errs.CodeOf(err) != errs.Cancelled {
		ch, serr := p.Stream(tctx, ChatRequest{Model: c.DefaultModel, MaxTokens: 16, Messages: []Message{UserText("Reply with OK.")}})
		if serr == nil {
			if _, cerr := Collect(ch, nil); cerr == nil {
				return TestResult{OK: true, Message: "Connected. The model answered."}, nil
			}
		}
	}
	return TestResult{Message: errs.From(err).Message}, nil
}

// ListModels lists the models of a provider.
func (s *Service) ListModels(ctx context.Context, providerID string) ([]Model, error) {
	_, p, err := s.provider(ctx, providerID)
	if err != nil {
		return nil, err
	}
	return p.ListModels(ctx)
}

// SavePreset validates and stores a preset.
func (s *Service) SavePreset(ctx context.Context, p Preset) (Preset, error) {
	if strings.TrimSpace(p.Name) == "" {
		return p, errs.New(errs.InvalidArgument, "The preset needs a name.").WithDetail("field: name")
	}
	if strings.TrimSpace(p.SystemText) == "" || len(p.SystemText) > 20_000 {
		return p, errs.New(errs.InvalidArgument, "The preset text must be between 1 and 20,000 characters.").WithDetail("field: systemText")
	}
	if p.DefaultIntent == "" {
		p.DefaultIntent = IntentChat
	}
	if !p.DefaultIntent.Valid() {
		return p, errs.Newf(errs.InvalidArgument, "Unknown intent %q.", p.DefaultIntent).WithDetail("field: defaultIntent")
	}
	if p.ID == "" {
		p.ID = s.IDs.New()
	}
	return p, s.Repo.SavePreset(ctx, p)
}

// ListPresets lists presets.
func (s *Service) ListPresets(ctx context.Context) ([]Preset, error) { return s.Repo.ListPresets(ctx) }

// DeletePreset removes a preset; a missing id is fine.
func (s *Service) DeletePreset(ctx context.Context, id string) error {
	return s.Repo.DeletePreset(ctx, id)
}

// Mode says whether the model may call tools.
type Mode string

// The modes.
const (
	ModeChat  Mode = "chat"
	ModeAgent Mode = "agent"
)

// SendRequest is one user message.
type SendRequest struct {
	ChatID     domain.ChatID
	ProviderID string
	Model      string // empty: the provider's default
	Effort     Effort
	Connection string // name or id; required for agent mode
	Intent     Intent // empty: free_chat
	Text       string
	Tables     []string
	EditorSQL  string
	LastError  string
	Result     *ResultSample
	Mode       Mode
	PresetID   string
}

// SendResult is what a finished message produced.
type SendResult struct {
	ChatID    domain.ChatID `json:"chatId"`
	MessageID string        `json:"messageId"`
	Text      string        `json:"text"`
	// SQL are the code blocks of the answer: proposals, never run by DBView.
	SQL        []string         `json:"sql,omitempty"`
	Chart      *ChartSuggestion `json:"chart,omitempty"`
	StopReason string           `json:"stopReason"`
	StopDetail string           `json:"stopDetail,omitempty"`
	Usage      Usage            `json:"usage"`
	Err        error            `json:"-"`
}

// SendHandle is returned as soon as the message is accepted. Done delivers one
// result when the run ends (also on error or cancel) and then closes.
type SendHandle struct {
	ChatID    domain.ChatID
	MessageID string
	Done      <-chan SendResult
}

const maxQuestionBytes = 100_000

// SendMessage stores the user's message and starts the run in the background.
// Tokens, tool calls and pending approvals go to sink (may be nil).
func (s *Service) SendMessage(ctx context.Context, req SendRequest, sink func(Update)) (SendHandle, error) {
	if req.Intent == "" {
		req.Intent = IntentChat
	}
	if req.Mode == "" {
		req.Mode = ModeChat
	}
	switch {
	case strings.TrimSpace(req.Text) == "":
		return SendHandle{}, errs.New(errs.InvalidArgument, "The message is empty.").WithDetail("field: text")
	case len(req.Text) > maxQuestionBytes:
		return SendHandle{}, errs.New(errs.InvalidArgument, "The message is too long.").WithDetail("field: text")
	case !req.Intent.Valid():
		return SendHandle{}, errs.Newf(errs.InvalidArgument, "Unknown intent %q.", req.Intent).WithDetail("field: intent")
	case req.Mode != ModeChat && req.Mode != ModeAgent:
		return SendHandle{}, errs.New(errs.InvalidArgument, `The mode must be "chat" or "agent".`).WithDetail("field: mode")
	case req.Mode == ModeAgent && req.Connection == "":
		return SendHandle{}, errs.New(errs.InvalidArgument, "Agent mode needs a connection.").WithDetail("field: connection")
	case !req.Effort.Valid():
		return SendHandle{}, errs.New(errs.InvalidArgument, "Effort must be low, medium, high, xhigh or max.").WithDetail("field: effort")
	}

	cfg, prov, err := s.provider(ctx, req.ProviderID)
	if err != nil {
		return SendHandle{}, err
	}
	model := req.Model
	if model == "" {
		model = cfg.DefaultModel
	}
	if model == "" {
		return SendHandle{}, errs.New(errs.InvalidArgument, "Pick a model for this provider.").WithDetail("field: model")
	}

	var (
		conn    domain.Connection
		dialect domain.Dialect
		pol     ContextPolicy
	)
	if req.Connection != "" {
		if conn, err = s.Conns.Resolve(ctx, req.Connection); err != nil {
			return SendHandle{}, err
		}
		if dialect, err = s.Conns.Dialect(conn); err != nil {
			return SendHandle{}, err
		}
		stored, _, err := s.Repo.GetContextPolicy(ctx, conn.ID)
		if err != nil {
			return SendHandle{}, err
		}
		pol = stored.Normalize()
	} else {
		pol = ContextPolicy{}.Normalize()
	}
	preset := ""
	if req.PresetID != "" {
		p, err := s.Repo.GetPreset(ctx, req.PresetID)
		if err != nil {
			return SendHandle{}, err
		}
		preset = p.SystemText
	}

	builder := Builder{Policy: pol}
	if req.Connection != "" {
		builder.Source = &connSource{schema: s.Schema, runner: s.Runner, ref: string(conn.ID), dialect: dialect}
	}
	built, err := builder.Build(ctx, ContextInput{
		Intent: req.Intent, Question: req.Text, Dialect: dialect, Database: conn.Database,
		SelectedTables: req.Tables, EditorSQL: req.EditorSQL, LastError: req.LastError, Result: req.Result,
		Preset: preset, Agent: req.Mode == ModeAgent,
	})
	if err != nil {
		return SendHandle{}, err
	}

	now := s.Now().UTC()
	chat, history, err := s.openChat(ctx, req, cfg, model, conn.ID, pol, now)
	if err != nil {
		return SendHandle{}, err
	}
	question, _ := Redact(strings.TrimSpace(req.Text))
	if _, err := s.Repo.AppendMessage(ctx, StoredMessage{
		ID: s.IDs.New(), ChatID: chat.ID, Role: StoredUser, Blocks: []Block{TextBlock{Text: question}}, Text: question, CreatedAt: now,
	}); err != nil {
		return SendHandle{}, err
	}

	msgID := s.IDs.New()
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s.mu.Lock()
	s.running[msgID] = cancel
	s.mu.Unlock()

	done := make(chan SendResult, 1)
	r := &run{
		s: s, req: req, cfg: cfg, prov: prov, model: model, conn: conn, dialect: dialect, pol: pol,
		built: built, chat: chat, history: history, msgID: msgID, emit: sink,
	}
	go func() {
		defer close(done)
		defer func() {
			s.mu.Lock()
			delete(s.running, msgID)
			s.mu.Unlock()
			cancel()
		}()
		res := r.execute(runCtx)
		done <- res
	}()
	return SendHandle{ChatID: chat.ID, MessageID: msgID, Done: done}, nil
}

// Ask is SendMessage that waits for the end. Cancelling ctx cancels the run.
func (s *Service) Ask(ctx context.Context, req SendRequest, sink func(Update)) (SendResult, error) {
	h, err := s.SendMessage(ctx, req, sink)
	if err != nil {
		return SendResult{}, err
	}
	select {
	case res := <-h.Done:
		return res, res.Err
	case <-ctx.Done():
		_ = s.CancelGeneration(context.WithoutCancel(ctx), h.MessageID)
		res := <-h.Done
		if res.Err == nil {
			res.Err = errs.From(ctx.Err())
		}
		return res, res.Err
	}
}

// CancelGeneration stops a running message and any statement it started.
// A message that already finished is fine.
func (s *Service) CancelGeneration(_ context.Context, messageID string) error {
	s.mu.Lock()
	cancel := s.running[messageID]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// openChat loads the chat (or creates it) and rebuilds its history for the model.
func (s *Service) openChat(ctx context.Context, req SendRequest, cfg ProviderConfig, model string, connID domain.ConnectionID, pol ContextPolicy, now time.Time) (Chat, []Message, error) {
	if req.ChatID == "" {
		title, _ := Redact(firstLine(req.Text, 60))
		c := Chat{ID: domain.ChatID(s.IDs.New()), Title: title, ConnectionID: connID, ProviderID: cfg.ID, Model: model, CreatedAt: now, UpdatedAt: now}
		return c, nil, s.Repo.CreateChat(ctx, c)
	}
	c, err := s.Repo.GetChat(ctx, req.ChatID)
	if err != nil {
		return c, nil, err
	}
	stored, err := s.Repo.ListMessages(ctx, c.ID)
	if err != nil {
		return c, nil, err
	}
	return c, historyMessages(stored, pol.MaxHistoryMessages), nil
}

func firstLine(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return truncate(s, n)
}

// historyMessages turns saved messages into model messages. Thinking blocks of
// earlier turns are dropped (the model needs them only inside one tool turn),
// and the window starts at a user message so no tool result is left without its call.
func historyMessages(stored []StoredMessage, maxN int) []Message {
	msgs := make([]Message, 0, len(stored))
	for _, m := range stored {
		var blocks []Block
		for _, b := range m.Blocks {
			if _, think := b.(ThinkingBlock); !think {
				blocks = append(blocks, b)
			}
		}
		if len(blocks) == 0 {
			continue
		}
		role := RoleUser
		if m.Role == StoredAssistant {
			role = RoleAssistant
		}
		msgs = append(msgs, Message{Role: role, Blocks: blocks})
	}
	if len(msgs) > maxN {
		msgs = msgs[len(msgs)-maxN:]
	}
	for len(msgs) > 0 && !startsWithText(msgs[0]) {
		msgs = msgs[1:]
	}
	return msgs
}

func startsWithText(m Message) bool {
	if m.Role != RoleUser {
		return false
	}
	for _, b := range m.Blocks {
		if _, ok := b.(ToolResultBlock); ok {
			return false
		}
	}
	return true
}

// run is one message's background work.
type run struct {
	s       *Service
	req     SendRequest
	cfg     ProviderConfig
	prov    Provider
	model   string
	conn    domain.Connection
	dialect domain.Dialect
	pol     ContextPolicy
	built   Built
	chat    Chat
	history []Message
	msgID   string
	emit    func(Update)
}

func (r *run) send(u Update) {
	if r.emit != nil {
		u.MessageID = r.msgID
		r.emit(u)
	}
}

func (r *run) execute(ctx context.Context) SendResult {
	res := SendResult{ChatID: r.chat.ID, MessageID: r.msgID}
	loop := &Loop{
		Provider: r.prov, Model: r.model, Effort: r.req.Effort, Emit: r.send,
		MaxTurns: r.s.Limits.MaxTurns, TokenBudget: r.s.Limits.TokenBudget,
	}
	if r.req.Mode == ModeAgent {
		policy := guard.PolicyRead
		if r.s.Policies != nil {
			p, err := r.s.Policies.AgentPolicy(ctx, r.conn.ID)
			if err != nil {
				return r.fail(res, err)
			}
			policy = p
		}
		loop.Tools = &DBTools{
			Connection: r.conn, Dialect: r.dialect, Policy: policy, Schema: r.s.Schema, Runner: r.s.Runner, Conns: r.s.Conns,
			Approver: r.s.Approver, Context: r.pol, Limits: r.s.Limits.Tools, Emit: r.send,
		}
	}

	msgs := append(append([]Message(nil), r.history...), UserText(r.built.User))
	lr, err := loop.Run(ctx, r.built.System, msgs)
	r.save(ctx, &res, lr)
	if err != nil {
		return r.fail(res, err)
	}

	// A chart answer must parse; one repair attempt, then the raw text is shown.
	if r.req.Intent == IntentChart && loop.Tools == nil {
		if _, perr := ParseChart(res.Text); perr != nil {
			repair := append(msgs, lr.Turns[len(lr.Turns)-1].Message, UserText("That was not valid. Reply with only the json block described in the instructions."))
			lr2, err := loop.Run(ctx, r.built.System, repair)
			r.save(ctx, &res, lr2)
			if err != nil {
				return r.fail(res, err)
			}
		}
		if c, perr := ParseChart(res.Text); perr == nil {
			res.Chart = &c
		}
	}
	res.SQL = ExtractSQL(res.Text)
	res.StopReason, res.StopDetail = lr.Stop, lr.StopDetail
	u := res.Usage
	r.send(Update{Type: "done", StopReason: res.StopReason, Usage: &u})
	return res
}

func (r *run) fail(res SendResult, err error) SendResult {
	e := errs.From(err)
	res.Err = e
	r.send(Update{Type: "error", Error: e})
	return res
}

// save stores the turns of a loop run and the "what was sent" record. It
// uses a context that survives cancellation so a cancelled run still keeps
// what it produced.
func (r *run) save(ctx context.Context, res *SendResult, lr LoopResult) {
	ctx = context.WithoutCancel(ctx)
	first := res.Text == "" && res.Usage.Total() == 0
	for _, t := range lr.Turns {
		role := StoredAssistant
		if t.Message.Role == RoleUser {
			role = StoredTool
		}
		text, _ := Redact(BlocksText(t.Message.Blocks))
		id := r.s.IDs.New()
		if role == StoredAssistant && first {
			id, first = r.msgID, false
		}
		if _, err := r.s.Repo.AppendMessage(ctx, StoredMessage{
			ID: id, ChatID: r.chat.ID, Role: role, Blocks: t.Message.Blocks, Text: text, Usage: t.Usage,
			StopReason: t.Stop, CreatedAt: r.s.Now().UTC(),
		}); err != nil {
			res.Err = err
		}
		if role == StoredAssistant {
			res.Text = t.Message.Text() // the answer is the text of the last assistant turn
		}
	}
	res.Usage.Add(lr.Usage)
	if lr.Request.Model != "" {
		_ = r.s.Repo.SetSentContext(ctx, r.msgID, r.sentText(lr.Request))
	}
}

// sentText is the exact record shown in the "what was sent" panel.
func (r *run) sentText(req ChatRequest) string {
	where := "leaves this machine"
	if r.cfg.IsLocal {
		where = "stays on this machine"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Provider: %s (%s), model %s. The prompt %s.\n", r.cfg.Name, r.cfg.Kind, req.Model, where)
	fmt.Fprintf(&sb, "Redacted %d credential-like values. Tables included: %s.", r.built.Redactions, orNone(r.built.Tables))
	if len(r.built.Omitted) > 0 {
		fmt.Fprintf(&sb, " Left out by the size limit: %s.", strings.Join(r.built.Omitted, ", "))
	}
	sb.WriteString("\n\n--- system ---\n" + req.System + "\n")
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			switch v := b.(type) {
			case TextBlock:
				fmt.Fprintf(&sb, "\n--- %s ---\n%s\n", m.Role, v.Text)
			case ThinkingBlock:
				fmt.Fprintf(&sb, "\n--- %s: thinking block (%d characters, sent back unchanged) ---\n", m.Role, len(v.Text))
			case ToolUseBlock:
				fmt.Fprintf(&sb, "\n--- assistant tool call: %s ---\n%s\n", v.Name, v.Input)
			case ToolResultBlock:
				fmt.Fprintf(&sb, "\n--- tool result ---\n%s\n", v.Content)
			}
		}
	}
	if len(req.Tools) > 0 {
		names := make([]string, len(req.Tools))
		for i, t := range req.Tools {
			names[i] = t.Name
		}
		fmt.Fprintf(&sb, "\n--- tools offered ---\n%s\n", strings.Join(names, ", "))
	}
	return sb.String()
}

func orNone(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}

// connSource reads a connection for the context builder.
type connSource struct {
	schema  SchemaReader
	runner  SQLRunner
	ref     string
	dialect domain.Dialect
}

func (c *connSource) Tables(ctx context.Context) ([]domain.ObjectRef, error) {
	return c.schema.Objects(ctx, c.ref, "", "", domain.KindTable)
}

func (c *connSource) Table(ctx context.Context, name string) (domain.TableDetail, error) {
	return c.schema.Table(ctx, c.ref, "", "", name)
}

func (c *connSource) Sample(ctx context.Context, table string, n int) ([]string, [][]string, error) {
	res, err := c.runner.Run(ctx, query.RunRequest{
		Connection: c.ref, SQL: fmt.Sprintf("SELECT * FROM %s LIMIT %d", quoteIdent(c.dialect, table), n), Limit: n,
		Caller: guard.Caller{Type: guard.CallerAgent, Policy: guard.PolicyRead}, Timeout: 30 * time.Second,
	})
	if err != nil || len(res.Statements) != 1 {
		return nil, nil, err
	}
	st := res.Statements[0]
	cols := make([]string, len(st.Columns))
	for i, col := range st.Columns {
		cols[i] = col.Name
	}
	rows := make([][]string, len(st.Rows))
	for i, row := range st.Rows {
		rows[i] = make([]string, len(row))
		for j, cell := range row {
			rows[i][j] = cell.String()
		}
	}
	return cols, rows, nil
}

// Chat management. These are thin: the repository does the work.

// ListChats lists chats, newest first.
func (s *Service) ListChats(ctx context.Context, limit int) ([]Chat, error) {
	return s.Repo.ListChats(ctx, limit)
}

// GetMessages returns the saved messages of a chat.
func (s *Service) GetMessages(ctx context.Context, id domain.ChatID) ([]StoredMessage, error) {
	return s.Repo.ListMessages(ctx, id)
}

// RenameChat changes a chat's title.
func (s *Service) RenameChat(ctx context.Context, id domain.ChatID, title string) error {
	title = strings.TrimSpace(title)
	if title == "" || len([]rune(title)) > 200 {
		return errs.New(errs.InvalidArgument, "The title must be between 1 and 200 characters.").WithDetail("field: title")
	}
	return s.Repo.RenameChat(ctx, id, title, s.Now().UTC())
}

// DeleteChat removes a chat and its messages.
func (s *Service) DeleteChat(ctx context.Context, id domain.ChatID) error {
	return s.Repo.DeleteChat(ctx, id)
}

// SearchChats finds messages by words.
func (s *Service) SearchChats(ctx context.Context, q string, limit int) ([]SearchHit, error) {
	if strings.TrimSpace(q) == "" {
		return nil, errs.New(errs.InvalidArgument, "Type something to search for.").WithDetail("field: query")
	}
	return s.Repo.SearchChats(ctx, q, limit)
}

// GetSentContext returns the exact text sent to the model for an answer.
func (s *Service) GetSentContext(ctx context.Context, messageID string) (string, error) {
	m, err := s.Repo.GetMessage(ctx, messageID)
	if err != nil {
		return "", err
	}
	if m.SentContext == "" {
		return "", errs.New(errs.NotFound, "No record of what was sent exists for that message.")
	}
	return m.SentContext, nil
}

// GetUsage sums the tokens of a chat.
func (s *Service) GetUsage(ctx context.Context, id domain.ChatID) (Usage, error) {
	return s.Repo.ChatUsage(ctx, id)
}

// ContextPolicyFor returns the saved limits of a connection (defaults when none).
func (s *Service) ContextPolicyFor(ctx context.Context, id domain.ConnectionID) (ContextPolicy, error) {
	p, _, err := s.Repo.GetContextPolicy(ctx, id)
	return p.Normalize(), err
}

// SetContextPolicy saves the AI limits of a connection.
func (s *Service) SetContextPolicy(ctx context.Context, id domain.ConnectionID, p ContextPolicy) error {
	if _, err := s.Conns.Resolve(ctx, string(id)); err != nil {
		return err
	}
	return s.Repo.SetContextPolicy(ctx, id, p.Normalize())
}
