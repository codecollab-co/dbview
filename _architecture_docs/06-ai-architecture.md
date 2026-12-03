# AI architecture

Goal: AI that helps with SQL and data work, works with your own model, and never gets more power than you give it.

## 1. Parts

```
UI chat / quick actions ──► AIService ──► ContextBuilder ──► PromptTemplates
MCP / CLI ─────────────────┘      │              │
                                  ▼              ▼
                           AgentLoop ◄──► ToolRegistry ──► core services (via Guard)
                                  │
                                  ▼
                           Provider (port)
        ┌──────────────┬──────────────┬─────────────┐
        Anthropic   OpenAI-compatible   Gemini    (later: Bedrock, Vertex, Foundry)
```

## 2. Providers

One port, small on purpose:

```go
type Provider interface {
    ListModels(ctx) ([]Model, error)
    Stream(ctx, req ChatRequest) (<-chan Event, error) // text, thinking summary, tool call, usage, stop
}
```

| Provider | Covers | Notes |
|---|---|---|
| `anthropic` | Claude models | Official Go SDK. API key only. Model id is whatever the user picks; the list comes from the Models API. |
| `openai-compatible` | OpenAI, Azure OpenAI, Ollama, LM Studio, vLLM, OpenRouter, and others with the same chat API | Base URL + key + model. Local servers are marked "stays on this machine". |
| `gemini` | Google models | API key; project id where needed. |

Later: Bedrock, Vertex, Foundry through each provider's own client class.

**Authentication rule.** DBView accepts API keys. It does not offer "Sign in with Claude" or share a Claude subscription's limits, because Anthropic does not allow that in third-party products without approval. Users who want to use their subscription run their own Claude Code in the built-in terminal (it is a separate program they log in to).

**Claude-specific rules** (checked against the current API guide on 2026-12-02; re-check before coding, because they change often):
- Use the official SDK, never raw HTTP.
- Stream every request; set `max_tokens` high enough for long answers.
- Use adaptive thinking; do not send a thinking budget. Expose `effort` as a setting (low to max).
- Do not send `temperature`, `top_p` or `top_k` (rejected on newer models).
- Do not force a tool with `tool_choice`; use automatic choice and strict tool schemas.
- Check `stop_reason` before reading content: handle `refusal` (show the category), `max_tokens` (offer "continue"), and `tool_use`.
- When thinking is on, return thinking blocks unchanged in later turns of the same conversation; never edit earlier turns of a thread (it breaks the model's saved reasoning).
- Optional fallback model for refusals is a setting, off by default.

## 3. Context builder

Goal: give the model enough schema to be right, and no more.

1. Input: the question, the active connection, optional selected tables (up to 8), the editor text and cursor, the last error.
2. Pick tables: selected ones first; then rank the rest by name and comment match to the question; add their foreign-key neighbours; stop at a token budget (default 6,000 tokens for schema).
3. Render compactly: `table(col type [pk|fk->t.c|nullable], ...)` plus index names for the chosen tables; dialect name and version; current schema.
4. Add sample rows only if the connection allows it (see security doc) and only for chosen tables.
5. Keep a record of exactly what was sent, shown in the "what was sent" panel.

## 4. Intents

Each intent is a prompt template in `ai/prompts/<intent>.tmpl`, versioned, with golden tests on rendering (no network).

`text_to_sql, explain_sql, optimize_sql, convert_sql, generate_crud, fix_error, annotate_columns, create_table, make_chart, ask_spreadsheet, dashboard_review, free_chat`.

Output contracts:
- SQL answers are returned in a fenced block plus short notes; the UI extracts the block as a proposal.
- Structured intents (`create_table`, `make_chart`, `annotate_columns`) use structured output with a JSON schema and are parsed and validated before reaching the UI.

## 5. Agent mode

A manual tool loop that we own, so approval gates are explicit.

Tools exposed to the model: `list_tables`, `describe_table`, `get_ddl`, `run_query`, `explain_query`, `sample_rows` (only if allowed), `list_connections` (names and ids only).

Loop rules:
- Max 12 tool turns per user message; max total tool-result size per turn; each result truncated (default 20 KB).
- Every tool call goes through the Guard with caller = `ai-agent` and the connection's agent policy.
- A write call pauses the loop and creates a pending action (see security doc). The model is told the outcome after approval or rejection.
- Cancel stops the stream and any running statement.
- Token usage and cost estimate shown per conversation; a per-conversation token budget stops runaway loops.

**External tools.** The same registry is exposed over MCP, so Claude Code or any MCP client can use DBView. Connecting external MCP servers into DBView's own agent is a Phase 3+ feature and uses the same approval screen.

## 6. Presets and sessions

- Presets are saved system prompts (name, text, default intent). They are appended to, never replace, the safety instructions.
- Chat sessions and messages are stored in the app database: id, title, connection, model, messages, tool calls, usage. Search is full-text (SQLite FTS5).
- Attachments (spreadsheets, CSV, text) are parsed locally into a table preview; only the preview and schema go to the model unless the user chooses to send more.

## 7. Evaluation

Prompts are code. A small eval set (30 questions on a sample database with known SQL) lives in `testdata/ai-eval/`; a script runs it against a chosen provider and reports exact-match of results. Run by hand before changing a prompt; it spends real tokens, so it is never part of normal CI.

## 8. Failure behaviour

| Failure | Result |
|---|---|
| Bad key or no network | `AI_PROVIDER_ERROR` with provider message; nothing else breaks |
| Rate limit | `AI_RATE_LIMITED` with retry-after; one automatic retry for short waits |
| Model returns invalid structured output | one repair attempt, then show raw text |
| Model proposes dangerous SQL | shown as a proposal; the Guard decides at run time |

## 9. As built (2026-12-02)

What exists in `backend/ai/`, `backend/store/ai.go` and `backend/internal/cli/ai.go`, and where it differs from the plan above.

- **Ports.** `ai` defines small ports (`Provider`, `Repository`, `SchemaReader`, `SQLRunner`, `Connections`, `PolicySource`, `Approver`, `Secrets`). `*schema.Service`, `*query.Service`, `*conn.Service`, the secret store and `store.AI` satisfy them; `ai` imports no driver or store.
- **Providers.** Anthropic uses `anthropic-sdk-go/v2` (streaming with `Accumulate`, SDK retries). The adaptive-thinking and `effort` fields are sent only to models that accept them (Opus 4.6+/5, Sonnet 4.6/5, Haiku 5, Fable, Mythos); no `budget_tokens`, sampling parameters or `tool_choice`. OpenAI-compatible and Gemini are plain HTTP with one `RetryPolicy` (500 ms doubling with jitter; `Retry-After` honoured up to 30 s, a longer wait returns `AI_RATE_LIMITED` at once), a 60 s header timeout and an idle-stream watchdog (default 120 s). Provider error text is scrubbed of keys before it becomes an `errs` error.
- **Keys.** Stored only in the secret store under `ai/provider/<id>`. `ProviderConfig.SecretRef` is `json:"-"`; the API shows `hasKey`. A save without a key keeps the old one; `ClearKey` removes it. The CLI reads a key only from `--key-env` or `--key-stdin`.
- **Intents built:** `text_to_sql`, `explain_sql`, `optimize_sql`, `fix_error`, `rewrite_sql` (format/convert), `free_chat`, `make_chart` (JSON, one repair, then raw text). Prompts are `ai/prompts/system.tmpl` with golden tests. Not built: `generate_crud`, `annotate_columns`, `create_table`, `ask_spreadsheet`, `dashboard_review`, attachments.
- **Context.** Schema is `table(col type pk|fk->t.c|null)`; the foreign keys are the real ones from `TableDetail.ForeignKeys`, and the prompt also pulls in the tables they point to. Sample rows and result samples are off unless the connection's context policy allows them. Password-like columns are masked, and `Redact` removes key-like text from everything sent or stored. The exact text sent is saved on the assistant message and shown by `GetSentContext`.
- **Agent.** Caller is `guard.CallerAgent`; the connection's agent policy (none, read, write with approval) decides. One statement per call. A write becomes `approval.Service.Request`, then the loop waits, then `Consume` once for that exact connection and SQL, then runs with `Approved: true`. Without an approver, writes are refused. Defaults: 12 tool rounds, 400,000 tokens, 20 KB per tool result; all three are settable. Tool results are labelled untrusted data. When a limit stops the loop, every pending tool call still gets a result so the saved chat stays valid.
- **Chats.** `chat`, `chat_message` (blocks as JSON, usage, sent context) and an FTS5 contentless table, migration `0150_ai.sql`. Thinking blocks are kept inside one tool turn and dropped from older history.
- **Not built:** refusal fallback model, `convert_sql` as its own intent, Bedrock, Vertex and Foundry.
- **Eval.** 30 cases and a sample SQLite database are in `backend/tests/ai/testdata/ai-eval/`, scored by running the reference and candidate queries and comparing rows. `go test ./tests/ai -run Eval` proves the scorer and the plumbing with an oracle model; `TestEvalAgainstClaude` runs only when `ANTHROPIC_API_KEY` is in the environment (bar: 24 of 30), and is skipped otherwise.
