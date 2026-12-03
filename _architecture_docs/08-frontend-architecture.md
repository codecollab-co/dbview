# Frontend architecture

React + TypeScript, written to the house TypeScript rules (`typescript-best-practices`). Detail: `_design_docs/04..06`.

## 1. Stack

| Concern | Choice | Why |
|---|---|---|
| Build | Vite | fast dev server, simple |
| UI | React 19, Tailwind CSS, shadcn/ui on Radix | own code, own tokens, accessible primitives |
| Core data | TanStack Query | caching, refetch, cancellation for calls into the core |
| UI-only state | Zustand | small stores, no providers |
| Forms | react-hook-form + Zod | user input is validated before it leaves |
| SQL editor | Monaco + own completion source | same editor as the reference app; loaded lazily |
| Result grid | canvas virtual grid (Glide Data Grid, to be confirmed in a Phase 1 spike) | smooth with large results; fallback TanStack Table + Virtual |
| Terminal | xterm.js | |
| Charts | ECharts (imported per chart type) | covers every chart type in the feature list |
| ER diagram | React Flow | |
| Panels | react-resizable-panels | |
| Command palette | cmdk | |
| Tests | Vitest, Testing Library, Playwright | |

Versions are pinned in Phase 0. Compatibility of the grid with the React version is the first spike.

## 2. Layers and folders

```
frontend/src/
  gen/          generated from Go (never edited by hand)
  api/          the only place that touches gen/: brands ids, builds unions, exposes typed calls
  features/     one folder per feature; may import api/, components/, lib/, state/
    connections/ explorer/ editor/ results/ table-designer/ data-edit/
    ai/ dashboards/ tasks/ terminal/ settings/ er/ diff/ transfer/ keyvalue/
  components/   design-system primitives and shared layout (no feature knowledge)
  state/        Zustand stores for UI-only state
  lib/          pure helpers (formatting, keyboard, ids)
  app/          shell: layout, providers, command palette, routing between workspaces
```

Import rules (ESLint `no-restricted-imports`): features may not import other features except through that feature's `index.ts`; nothing outside `api/` imports `gen/`; `components/` imports nothing from `features/`.

## 3. Types and the contract

- Go structs are the single source of truth. Wails generates TypeScript models into `gen/`.
- `api/` wraps them once:
  - IDs become **branded types** (`ConnectionId`, `SessionId`, `ExecutionId`, `TaskId`, ...), so they cannot be mixed.
  - Tagged Go structs become **discriminated unions** (`ExecutionState`, `TunnelState`, `Cell`, `ChatEvent`, `TaskState`). The unions and their narrowing live in `api/`, so no other file casts.
  - Fixed value sets are `as const` objects with derived union types, not enums.
- Data coming from our own core is trusted and not re-validated. Data typed by the user (forms, pasted JSON, search boxes) is validated with Zod at the form boundary. Anything read from a file is validated by the core, not the UI.
- `unknown` for any value the UI receives without a type (clipboard, drop events, caught errors). Caught errors are narrowed with `instanceof Error` or a `CoreError` guard.

## 4. State rules

| Kind of state | Where | Example |
|---|---|---|
| Data owned by the core | TanStack Query cache | connection list, schema tree nodes, history |
| Live streams | event subscription feeding the cache or a store | rows page, AI tokens, task progress, terminal data |
| UI-only | Zustand | open tabs, panel sizes, selected tree node, palette open |
| Persisted UI state | saved through the core (`Settings`, `WorkspaceState`), not browser storage | layout, open consoles, theme |
| Form state | react-hook-form | connection form |

A derived value is computed, not stored. Each open tab is a discriminated union (`ConsoleTab | TableTab | DesignerTab | ErTab | ...`) with its own fields only.

## 5. Streaming and the grid

- Query results: the core sends `query.columns` then the first page; the grid asks for later pages by row range. The grid never holds more than a window plus a margin; the core owns the buffer.
- Cell values are tagged (see driver doc section 7); the renderer chooses format by tag and column type. Long text and bytes show a preview and open in a side viewer.
- Editing writes into a **pending change set** in the data-edit feature, with a visible count and a preview of the SQL before submit.
- AI tokens append to the message in a ref and flush to React state at most every 50 ms.

## 6. Performance budget

| Item | Target | How it is held |
|---|---|---|
| First paint | under 300 ms after window shown | small shell, heavy features lazy |
| Initial JS | under 350 KB gzipped | dynamic `import()` for ECharts, React Flow, xterm.js, the grid, Monaco (editor and workers) |
| Tree with 50k tables | stays responsive | virtualised tree, paged object lists |
| Typing in the editor | no dropped frames | completion computed from a cached metadata snapshot in a worker |
| Result scroll | 60 fps on 1M-row table views | canvas grid, range fetch, no per-cell React components |

Targets are checked with a recorded benchmark in Phase 1 and CI size budgets.

## 7. Accessibility and keyboard

- Everything reachable by keyboard; a command palette lists every action with its shortcut.
- Tree, tabs and menus use proper roles through Radix. Focus returns to where it was after a dialog closes.
- The canvas grid is not readable by screen readers, so each grid has "copy as text" and a "view as table" fallback.
- Colours meet 4.5:1 for text (checked in the design system doc). Colour is never the only signal; production is also labelled in text.
- Respects the OS reduced-motion setting.

## 8. Theming and text

- Colours, spacing, radius and type scale are CSS variables defined once; light and dark are two value sets.
- All text goes through a message catalog from day one (English first), so other languages are a data change.

## 9. TypeScript configuration

`strict`, `noUncheckedIndexedAccess`, `skipLibCheck`, `esModuleInterop`, `isolatedModules`, `verbatimModuleSyntax`, `moduleDetection: force`, `resolveJsonModule`, `allowJs`, `target: es2022`, `lib: [es2022, dom, dom.iterable]`, `module: Preserve`, `noEmit: true`. `tsc` runs in CI as the type check. Linter: oxlint at first (ESLint if a rule needs it) with `no-explicit-any`, `method-signature-style: property`, `no-redeclare`, `consistent-type-imports`.

Code rules that apply throughout: default to `type`; `interface extends` when inheriting; no `enum`, no `namespace`; no `any`, no `!`, no `as unknown as`; `@ts-expect-error` with a reason only; return types on exported functions; none on components; `readonly` arrays for parameters; props typed from `ComponentProps` where wrapping HTML elements.

## 10. Testing

| Level | Tool | Scope |
|---|---|---|
| Unit | Vitest | `lib/`, reducers, unions, formatters |
| Component | Testing Library | forms, tree, tabs, approvals |
| Contract | Vitest against a fake core that implements the generated interface | each `api/` function |
| End to end | Playwright against the UI with a test-only HTTP adapter over the real core and Docker databases | the flows in the test plan |
| Visual | Playwright screenshots of key screens in both themes | review by eye, not pixel gates |
