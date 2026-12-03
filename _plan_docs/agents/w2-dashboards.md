# Status: w2-dashboards (round 2, wave 2)

## Done
- Backend `core/dashboard` (types, params, service, run, exchange, suggest), `store/dashboard.go`, migration `0450_dashboard.sql`, `DashboardService` (14 methods in `internal/app/api/dashboard.go`), CLI `dbview charts list|run|export`, AI chart suggestion. Charts are reads only (Guard plus `ReadOnlyCheck`, also on full-access connections); row and time caps; result cache with an as-of time; `{{name}}` and `{{range.from}}`/`{{range.to}}` are bound, never pasted; export has no credentials, import is validated (dry run, connection mapping, hostile files refused).
- UI `frontend/src/features/dashboards` (lazy chunk, 22.6 KB gzip; initial bundle about 249 KB gzip, under the 350 KB limit): list, grid edit (drag, resize, keyboard), chart builder, bar, line, area, pie, donut, scatter, heatmap, number, table; tooltips, legends (2 or more series), empty and error states, refresh controls with as-of time (manual, on open, interval), presentation mode, PNG for a chart and for a dashboard, JSON export and import, "Chart" button in the results toolbar through `registry.ts` (`chartFromResult`), AI suggest.
- Own SVG renderers, no chart library. Palettes (default and warm) plus a sequential ramp live in `tokens.css`; validated with the dataviz script for both themes; date axes show "Nov 2" style labels.
- Tests: Go with live PG 55433, MySQL 55434, MariaDB 55435 and SQLite, `go test -race` green on `./tests/dashboard`, `./tests/cli` (16 goldens), full `./tests/app` (including `TestZZEveryMethodIsCalled`); `go vet -tags desktop` and `golangci-lint --build-tags desktop` clean (0 issues). Vitest: 5 files (palette contrast, layout, scale, model, params), whole suite 35 files, 322 tests passing. Playwright (headless, port 55465, database `w2_dash`, dropped afterwards; `demo` only read): 21 specs passing: `dash-builder` 7, `dash-dashboard` 8, `dash-results` 1, `dash-visual` 5 (axe wcag2a/2aa clean in both themes for list, dashboard, edit, builder; screenshots and PNG exports looked at by eye in both themes).
- User test guide: section 3.15. Parity: R47, R48, R49 set to Built (R55 was already Built).

## Open
- Orchestrator: run `PATH="$HOME/go/bin:$PATH" make bindings`, then swap `frontend/src/api/dashboards.ts` (temporary typed client; I did not run `make bindings`).
- Not built: rose, funnel, waterfall, histogram, combo, word cloud; drill-down and cross-chart filters.
- Dual axis is opt-in ("Draw on the right axis"). This deviates from the dataviz rule "never dual-axis"; the tooltip and legend name the axis and the guide advises two charts instead.
- Light-theme palette slots below 3:1 against the surface rely on the legend and the table view.
- PNG download was only verified in Chromium. In the Wails web view it may not save; the image is also copied to the clipboard as the fallback.
- The unsaved dashboard draft is lost if the Dashboards tab unmounts.
- The fake core (`?api=fake`) has no dashboards; the screens say so.
- `pnpm typecheck` still fails only in `tests/navModels.test.ts` (another agent). `tokens.test.ts` is affected by hex colours in `er/exportImage.ts` (another agent's file) when run in the full suite at the time of my earlier run; the latest full suite was green.

## Files touched outside my ownership
- Frontend: `src/app/shell/Shell.tsx` (one import), `src/app/registry.ts` (re-export `chartFromResult`), `src/features/results/ResultView.tsx` (Chart button), `src/styles/tokens.css` (chart colour block appended), `frontend/.gitignore` (`dist-e2e-dash`, `test-results-dash`).
- Backend: `internal/app/app.go`, `internal/app/api/api.go`, `cmd/dbview-app/main.go`, `cmd/dbview/main.go`, `internal/cli/root.go`.
- Docs: `_design_docs/09-e2e-adapter-contract.md` (section 3.14), `_plan_docs/13-user-test-guide.md` (3.15 and one line in section 4), `_plan_docs/04-parity-matrix.md` (R47-R49), `~/.claude-failures/dbview.md`.

## Needs from other agents
- Orchestrator: regenerate bindings and swap the temporary client (above).
- ai agent: `ai.ParseChart` accepts only {title,type,x,y,sql}, types bar/line/pie/scatter/table, requires non-empty sql, and rejects unknown fields; so a suggestion never proposes heatmap, area, donut or number.
- er agent: `er/exportImage.ts` hex colours break `tokens.test.ts` if still present.
