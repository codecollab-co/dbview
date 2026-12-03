package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/codecollab-co/dbview/ai"
	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// AI is the repository for AI providers, presets, chats and per-connection limits.
type AI struct {
	db *sql.DB
}

// AI returns the repository backed by this database.
func (d *DB) AI() *AI { return &AI{db: d.sql} }

var _ ai.Repository = (*AI)(nil)

func aiTS(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func aiParseTS(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func aiNotFound(what string) error { return errs.Newf(errs.NotFound, "No %s has that id.", what) }

// Providers

const providerColumns = `id, kind, name, base_url, default_model, secret_ref, options_json, is_local, updated_at`

func scanProvider(row scanner) (ai.ProviderConfig, error) {
	var (
		p       ai.ProviderConfig
		kind    string
		opts    string
		local   int
		updated string
	)
	if err := row.Scan(&p.ID, &kind, &p.Name, &p.BaseURL, &p.DefaultModel, &p.SecretRef, &opts, &local, &updated); err != nil {
		return p, err
	}
	p.Kind, p.IsLocal, p.UpdatedAt, p.HasKey = ai.ProviderKind(kind), local != 0, aiParseTS(updated), p.SecretRef != ""
	if err := json.Unmarshal([]byte(opts), &p.Options); err != nil {
		return p, err
	}
	return p, nil
}

// SaveProvider inserts or updates a provider by id.
func (r *AI) SaveProvider(ctx context.Context, p ai.ProviderConfig) error {
	opts, err := json.Marshal(p.Options)
	if err != nil {
		return internal("Could not save the provider.", err)
	}
	local := 0
	if p.IsLocal {
		local = 1
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO ai_provider (`+providerColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, name=excluded.name, base_url=excluded.base_url,
			default_model=excluded.default_model, secret_ref=excluded.secret_ref, options_json=excluded.options_json,
			is_local=excluded.is_local, updated_at=excluded.updated_at`,
		p.ID, string(p.Kind), p.Name, p.BaseURL, p.DefaultModel, p.SecretRef, string(opts), local, aiTS(p.UpdatedAt))
	if err != nil {
		return internal("Could not save the provider.", err)
	}
	return nil
}

// GetProvider returns a provider, or NOT_FOUND.
func (r *AI) GetProvider(ctx context.Context, id string) (ai.ProviderConfig, error) {
	p, err := scanProvider(r.db.QueryRowContext(ctx, `SELECT `+providerColumns+` FROM ai_provider WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, aiNotFound("AI provider")
	}
	if err != nil {
		return p, internal("Could not read the provider.", err)
	}
	return p, nil
}

// ListProviders returns all providers by name.
func (r *AI) ListProviders(ctx context.Context) ([]ai.ProviderConfig, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+providerColumns+` FROM ai_provider ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, internal("Could not read the providers.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []ai.ProviderConfig{}
	for rows.Next() {
		p, err := scanProvider(rows)
		if err != nil {
			return nil, internal("A saved provider is damaged.", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeleteProvider removes a provider; a missing id is fine.
func (r *AI) DeleteProvider(ctx context.Context, id string) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM ai_provider WHERE id = ?`, id); err != nil {
		return internal("Could not delete the provider.", err)
	}
	return nil
}

// Presets

// SavePreset inserts or updates a preset by id.
func (r *AI) SavePreset(ctx context.Context, p ai.Preset) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO ai_preset (id, name, system_text, default_intent) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, system_text=excluded.system_text, default_intent=excluded.default_intent`,
		p.ID, p.Name, p.SystemText, string(p.DefaultIntent))
	if err != nil {
		return internal("Could not save the preset.", err)
	}
	return nil
}

// GetPreset returns a preset, or NOT_FOUND.
func (r *AI) GetPreset(ctx context.Context, id string) (ai.Preset, error) {
	var p ai.Preset
	var intent string
	err := r.db.QueryRowContext(ctx, `SELECT id, name, system_text, default_intent FROM ai_preset WHERE id = ?`, id).
		Scan(&p.ID, &p.Name, &p.SystemText, &intent)
	if errors.Is(err, sql.ErrNoRows) {
		return p, aiNotFound("AI preset")
	}
	if err != nil {
		return p, internal("Could not read the preset.", err)
	}
	p.DefaultIntent = ai.Intent(intent)
	return p, nil
}

// ListPresets returns all presets by name.
func (r *AI) ListPresets(ctx context.Context) ([]ai.Preset, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, name, system_text, default_intent FROM ai_preset ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, internal("Could not read the presets.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []ai.Preset{}
	for rows.Next() {
		var p ai.Preset
		var intent string
		if err := rows.Scan(&p.ID, &p.Name, &p.SystemText, &intent); err != nil {
			return nil, internal("A saved preset is damaged.", err)
		}
		p.DefaultIntent = ai.Intent(intent)
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeletePreset removes a preset; a missing id is fine.
func (r *AI) DeletePreset(ctx context.Context, id string) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM ai_preset WHERE id = ?`, id); err != nil {
		return internal("Could not delete the preset.", err)
	}
	return nil
}

// Chats

// CreateChat inserts a chat.
func (r *AI) CreateChat(ctx context.Context, c ai.Chat) error {
	var conn, prov any
	if c.ConnectionID != "" {
		conn = string(c.ConnectionID)
	}
	if c.ProviderID != "" {
		prov = c.ProviderID
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO chat (id, title, connection_id, provider_id, model, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		string(c.ID), c.Title, conn, prov, c.Model, aiTS(c.CreatedAt), aiTS(c.UpdatedAt))
	if err != nil {
		return internal("Could not create the chat.", err)
	}
	return nil
}

const chatColumns = `id, title, COALESCE(connection_id, ''), COALESCE(provider_id, ''), model, created_at, updated_at`

func scanChat(row scanner) (ai.Chat, error) {
	var c ai.Chat
	var id, conn, created, updated string
	if err := row.Scan(&id, &c.Title, &conn, &c.ProviderID, &c.Model, &created, &updated); err != nil {
		return c, err
	}
	c.ID, c.ConnectionID, c.CreatedAt, c.UpdatedAt = domain.ChatID(id), domain.ConnectionID(conn), aiParseTS(created), aiParseTS(updated)
	return c, nil
}

// GetChat returns a chat, or NOT_FOUND.
func (r *AI) GetChat(ctx context.Context, id domain.ChatID) (ai.Chat, error) {
	c, err := scanChat(r.db.QueryRowContext(ctx, `SELECT `+chatColumns+` FROM chat WHERE id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return c, aiNotFound("chat")
	}
	if err != nil {
		return c, internal("Could not read the chat.", err)
	}
	return c, nil
}

// ListChats returns chats, most recently updated first.
func (r *AI) ListChats(ctx context.Context, limit int) ([]ai.Chat, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+chatColumns+` FROM chat ORDER BY updated_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, internal("Could not read the chats.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []ai.Chat{}
	for rows.Next() {
		c, err := scanChat(rows)
		if err != nil {
			return nil, internal("A saved chat is damaged.", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// RenameChat changes the title; NOT_FOUND when the id is unknown.
func (r *AI) RenameChat(ctx context.Context, id domain.ChatID, title string, at time.Time) error {
	res, err := r.db.ExecContext(ctx, `UPDATE chat SET title = ?, updated_at = ? WHERE id = ?`, title, aiTS(at), string(id))
	if err != nil {
		return internal("Could not rename the chat.", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return aiNotFound("chat")
	}
	return nil
}

// DeleteChat removes a chat, its messages and their search entries; a missing id is fine.
func (r *AI) DeleteChat(ctx context.Context, id domain.ChatID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return internal("Could not delete the chat.", err)
	}
	defer func() { _ = tx.Rollback() }()
	// The search index is not covered by the foreign key cascade, so clear it first.
	if _, err := tx.ExecContext(ctx, `DELETE FROM chat_fts WHERE rowid IN (SELECT rowid FROM chat_message WHERE chat_id = ?)`, string(id)); err != nil {
		return internal("Could not delete the chat.", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM chat WHERE id = ?`, string(id)); err != nil {
		return internal("Could not delete the chat.", err)
	}
	return tx.Commit()
}

// Messages

// AppendMessage stores a message at the next sequence number and indexes its text.
func (r *AI) AppendMessage(ctx context.Context, m ai.StoredMessage) (ai.StoredMessage, error) {
	content, err := ai.MarshalBlocks(m.Blocks)
	if err != nil {
		return m, internal("Could not save the message.", err)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return m, internal("Could not save the message.", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM chat_message WHERE chat_id = ?`, string(m.ChatID)).Scan(&m.Seq); err != nil {
		return m, internal("Could not save the message.", err)
	}
	var sent any
	if m.SentContext != "" {
		sent = m.SentContext
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO chat_message (id, chat_id, seq, role, content_json, text, sent_context, usage_in, usage_out,
			usage_cache_read, usage_cache_write, stop_reason, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, string(m.ChatID), m.Seq, m.Role, string(content), m.Text, sent, m.Usage.InputTokens, m.Usage.OutputTokens,
		m.Usage.CacheReadTokens, m.Usage.CacheWriteTokens, m.StopReason, aiTS(m.CreatedAt))
	if err != nil {
		return m, internal("Could not save the message.", err)
	}
	rowid, err := res.LastInsertId()
	if err != nil {
		return m, internal("Could not save the message.", err)
	}
	if strings.TrimSpace(m.Text) != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO chat_fts(rowid, text) VALUES (?, ?)`, rowid, m.Text); err != nil {
			return m, internal("Could not index the message for search.", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE chat SET updated_at = ? WHERE id = ?`, aiTS(m.CreatedAt), string(m.ChatID)); err != nil {
		return m, internal("Could not save the message.", err)
	}
	return m, tx.Commit()
}

const messageColumns = `id, chat_id, seq, role, content_json, text, COALESCE(sent_context, ''), usage_in, usage_out,
	usage_cache_read, usage_cache_write, stop_reason, created_at`

func scanMessage(row scanner) (ai.StoredMessage, error) {
	var (
		m             ai.StoredMessage
		chat, content string
		created       string
	)
	if err := row.Scan(&m.ID, &chat, &m.Seq, &m.Role, &content, &m.Text, &m.SentContext, &m.Usage.InputTokens, &m.Usage.OutputTokens,
		&m.Usage.CacheReadTokens, &m.Usage.CacheWriteTokens, &m.StopReason, &created); err != nil {
		return m, err
	}
	blocks, err := ai.UnmarshalBlocks([]byte(content))
	if err != nil {
		return m, err
	}
	m.ChatID, m.Blocks, m.CreatedAt = domain.ChatID(chat), blocks, aiParseTS(created)
	return m, nil
}

// ListMessages returns a chat's messages in order.
func (r *AI) ListMessages(ctx context.Context, id domain.ChatID) ([]ai.StoredMessage, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+messageColumns+` FROM chat_message WHERE chat_id = ? ORDER BY seq`, string(id))
	if err != nil {
		return nil, internal("Could not read the messages.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []ai.StoredMessage{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, internal("A saved message is damaged.", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetMessage returns one message, or NOT_FOUND.
func (r *AI) GetMessage(ctx context.Context, id string) (ai.StoredMessage, error) {
	m, err := scanMessage(r.db.QueryRowContext(ctx, `SELECT `+messageColumns+` FROM chat_message WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return m, aiNotFound("message")
	}
	if err != nil {
		return m, internal("Could not read the message.", err)
	}
	return m, nil
}

// SetSentContext records what was sent for the answer with this id.
func (r *AI) SetSentContext(ctx context.Context, messageID, sent string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE chat_message SET sent_context = ? WHERE id = ?`, sent, messageID)
	if err != nil {
		return internal("Could not save the record of what was sent.", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return aiNotFound("message")
	}
	return nil
}

// SearchChats finds messages containing all the words of q (prefix match on each).
func (r *AI) SearchChats(ctx context.Context, q string, limit int) ([]ai.SearchHit, error) {
	match := ftsQuery(q)
	if match == "" {
		return []ai.SearchHit{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT c.id, c.title, m.id, m.role, m.text
		FROM chat_fts f JOIN chat_message m ON m.rowid = f.rowid JOIN chat c ON c.id = m.chat_id
		WHERE chat_fts MATCH ? ORDER BY rank LIMIT ?`, match, limit)
	if err != nil {
		return nil, internal("Could not search the chats.", err)
	}
	defer func() { _ = rows.Close() }()
	out := []ai.SearchHit{}
	for rows.Next() {
		var h ai.SearchHit
		var chat, text string
		if err := rows.Scan(&chat, &h.ChatTitle, &h.MessageID, &h.Role, &text); err != nil {
			return nil, internal("A search result is damaged.", err)
		}
		h.ChatID, h.Excerpt = domain.ChatID(chat), excerpt(text, q)
		out = append(out, h)
	}
	return out, rows.Err()
}

// ftsQuery turns what a person typed into a safe FTS5 query: every word is a
// quoted prefix term, so operators and punctuation in the input do nothing.
func ftsQuery(q string) string {
	var terms []string
	for _, w := range strings.FieldsFunc(q, func(r rune) bool { return !isWordRune(r) }) {
		terms = append(terms, `"`+w+`"*`)
	}
	return strings.Join(terms, " ")
}

func isWordRune(r rune) bool {
	return r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127
}

// excerpt shows about 120 characters around the first word of q found in text.
func excerpt(text, q string) string {
	text = strings.Join(strings.Fields(text), " ")
	rs := []rune(text)
	at := 0
	lower := strings.ToLower(text)
	for _, w := range strings.Fields(strings.ToLower(q)) {
		if i := strings.Index(lower, w); i >= 0 {
			at = len([]rune(lower[:i]))
			break
		}
	}
	start := max(at-40, 0)
	end := min(start+120, len(rs))
	s := string(rs[start:end])
	if start > 0 {
		s = "..." + s
	}
	if end < len(rs) {
		s += "..."
	}
	return s
}

// ChatUsage sums the tokens of a chat.
func (r *AI) ChatUsage(ctx context.Context, id domain.ChatID) (ai.Usage, error) {
	var u ai.Usage
	err := r.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(usage_in), 0), COALESCE(SUM(usage_out), 0), COALESCE(SUM(usage_cache_read), 0), COALESCE(SUM(usage_cache_write), 0)
		FROM chat_message WHERE chat_id = ?`, string(id)).Scan(&u.InputTokens, &u.OutputTokens, &u.CacheReadTokens, &u.CacheWriteTokens)
	if err != nil {
		return u, internal("Could not total the tokens.", err)
	}
	return u, nil
}

// Per-connection limits

// GetContextPolicy returns the saved limits of a connection and whether any were saved.
func (r *AI) GetContextPolicy(ctx context.Context, id domain.ConnectionID) (ai.ContextPolicy, bool, error) {
	var raw string
	err := r.db.QueryRowContext(ctx, `SELECT policy_json FROM ai_context_policy WHERE connection_id = ?`, string(id)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ai.ContextPolicy{}, false, nil
	}
	if err != nil {
		return ai.ContextPolicy{}, false, internal("Could not read the AI limits.", err)
	}
	var p ai.ContextPolicy
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return p, false, internal("The saved AI limits are damaged.", err)
	}
	return p, true, nil
}

// SetContextPolicy saves the limits of a connection.
func (r *AI) SetContextPolicy(ctx context.Context, id domain.ConnectionID, p ai.ContextPolicy) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return internal("Could not save the AI limits.", err)
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO ai_context_policy (connection_id, policy_json, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(connection_id) DO UPDATE SET policy_json = excluded.policy_json, updated_at = excluded.updated_at`,
		string(id), string(raw), aiTS(time.Now()))
	if err != nil {
		return internal("Could not save the AI limits.", err)
	}
	return nil
}
