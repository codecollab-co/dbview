# Status: ai (agent 5)

## Done
- `backend/ai/`: one `Provider` port with three providers. Anthropic through `anthropic-sdk-go/v2` v2.17.0 (default `claude-opus-5-5`, configurable; streaming, adaptive thinking and `effort` only on models that accept them, strict tools, `stop_reason` handling incl. refusal and max_tokens). OpenAI-compatible (OpenAI, Azure, Ollama, LM Studio, vLLM, OpenRouter) and Gemini over HTTP with shared retry/backoff, Retry-After (cap 30 s), header timeout, idle-stream watchdog, error mapping to `errs` (`AI_PROVIDER_ERROR`, `AI_RATE_LIMITED`, `CANCELLED`, ...) and key scrubbing. Token usage on every call.
- Keys only in the secret store, write-only in every surface (struct, JSON, list, CLI, errors, saved chat).
- Context builder: per-connection limits (schema token budget, sample rows, result sample, deny columns), redaction (`ai.Redact`, masked password-like columns), untrusted `<data>` blocks with tag escaping, and the exact "what was sent" text saved per message (`GetSentContext`). Intents: text_to_sql, explain_sql, optimize_sql, fix_error, rewrite_sql, free_chat, make_chart.
- Agent loop with tools `list_tables`, `describe_table`, `get_ddl`, `run_query`, `explain_query`, `sample_rows` (only if allowed), `list_connections`. Every SQL goes through the Guard as `CallerAgent` with the connection's agent policy; writes become `approval.Service` requests and run once, with `Approved: true`, only after approval; no approver means refusal. 12-turn limit, 400k-token budget, 20 KB tool results, cancel (also while waiting for approval); unrun tool calls always get a result.
- `backend/store/ai.go` + `migrations/0150_ai.sql`: providers, presets, chats, messages (blocks, usage, sent context), FTS5 search, context policy.
- CLI `backend/internal/cli/ai.go`: `ai providers list|add|test|delete`, `ai ask --intent ... [--agent]`. Keys only by `--key-env` or `--key-stdin`. A failed `providers test` exits non-zero and still returns the result as data.
- Wiring: `backend/internal/app/ai.go` (`newAI`), one field in `Services` and `app.App`.
- Tests: `backend/tests/ai` has 71 passing test runs with `-race` (91 incl. sub-tests started), 1 skipped (`TestEvalAgainstClaude`: `ANTHROPIC_API_KEY` is not set, so no real model call was made). They cover: fake HTTP servers for all three providers (streaming, 4xx/5xx mapping, 429 with Retry-After, malformed chunk and tool arguments, truncated stream, stalled stream, no key leak); golden prompts for each intent; store (round trip, FTS, delete, policy); service (keys write-only, validation, sent record, follow-up history, cancel, refusal, chart repair, presets, local server); agent (tools, prompt injection in a table value under five policy/mode combinations, approved write through the real approval service, rejected/expired/no approver, step and token limits, cancel during approval, tool validation and truncation, no cross-connection access); CLI; eval (30 cases sound, scorer rejects wrong answers, oracle model scores 30/30).
- `golangci-lint --build-tags desktop` clean on `ai`, `store/ai.go`, `tests/ai`, `internal/app`, `internal/cli/ai.go`; `go vet` and `gofmt` clean.
- Docs: `_architecture_docs/06` section 9 "As built"; parity R50, R51, R53, R55 Built (backend, CLI), R52 Built (backend).

## Open
- No real model was called: the eval against Claude (`TestEvalAgainstClaude`, bar 24/30) and the real prompts are untested against a live API. Run with `ANTHROPIC_API_KEY` set.
- Not built: generate_crud, annotate_columns, create_table, ask_spreadsheet, dashboard_review, attachments, refusal fallback model, Bedrock/Vertex/Foundry, a "continue" action after max_tokens (stop reason is reported only).
- Foreign keys in the schema prompt are guessed from `<name>_id` columns (`fk?`) because `schema.TableDetail` has no FKs.
- Azure, Gemini and vLLM were only run against fake servers.
- The UI binding for AI (`AIService` in app-api) and the MCP tools for the agent registry are not written.

## Files touched outside my ownership
- `backend/internal/cli/root.go` (Edit: import, `AI *ai.Service` in `Services`).
- `backend/internal/app/app.go` (Edit: import, `AI` field, `approvals :=` variable, `AI: newAI(...)`); new file `backend/internal/app/ai.go`.
- `backend/cmd/dbview/main.go` (Edit: `AI: a.AI`).
- `backend/go.mod`, `go.sum` (`go get github.com/anthropics/anthropic-sdk-go/v2@v2.17.0`, plus transitive deps).
- `_plan_docs/04-parity-matrix.md` (R50-R53, R55).
- `~/.claude-failures/dbview.md` (5 lines).

## Needs from other agents
- app-api: an `AIService` binding over `ai.Service` (`SendMessage` updates as events, `CancelGeneration`, `GetSentContext`, provider CRUD with write-only keys) and approval UI for `pending` updates.
- runtime-mcp: expose the agent tools (`ai.DBTools`) over MCP if wanted; `approval.Service` must keep `Request/Wait/Consume` as used by `ai.NewApprover`.
- schema/core owner: foreign keys on `TableDetail` would replace the `fk?` guess.
- orchestrator: run `make check`; `internal/cli` compiled for me at the end but other agents were still editing it.
