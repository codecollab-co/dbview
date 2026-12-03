# UI design system

Our own colours and components. Values below are the starting point; they live as CSS variables in `frontend/src/styles/tokens.css` and nowhere else.

## 1. Principles

- Calm neutral surfaces; one accent colour; colour is used for meaning (state, environment), not decoration.
- Dense, readable: 13 px UI text, 12 px for grids and meta text, 14 px editor.
- Same component for same job everywhere.
- Light and dark are equal citizens.

## 2. Colour tokens

Contrast ratios were computed on 2026-12-02 (WCAG formula).

| Token | Dark | Light | Use |
|---|---|---|---|
| `bg` | `#0E1217` | `#F6F8FB` | window background |
| `surface` | `#151B23` | `#FFFFFF` | panels, editor |
| `raised` | `#1C2430` | `#EEF2F7` | headers, hover, menus |
| `border` | `#2A3441` | `#D9E0EA` | dividers (decorative) |
| `text` | `#E7ECF3` | `#18212D` | primary text |
| `muted` | `#9AA7B8` | `#556275` | secondary text |
| `accent` | `#5B9DFF` | `#1F63E6` | primary actions, focus, selection |
| `accent-text` | `#0B1220` | `#FFFFFF` | text on accent |
| `ok` | `#3DD68C` | `#12805A` | success |
| `warn` | `#F2B84B` | `#8F5F00` | warnings |
| `danger` | `#FF6B6B` | `#C93C3C` | errors, destructive, production |

| Pair | Dark | Light | Target |
|---|---|---|---|
| text on bg | 15.8 | 15.3 | 4.5 |
| text on surface | 14.6 | 16.2 | 4.5 |
| muted on surface | 7.1 | 6.2 | 4.5 |
| muted on raised | 6.4 | 5.5 | 4.5 |
| accent on bg | 6.9 | 5.0 | 3.0 (UI) |
| accent-text on accent | 6.9 | 5.3 | 4.5 |
| ok / warn / danger on surface | 9.2 / 9.7 / 6.2 | 4.9 / 5.5 / 5.0 | 4.5 |

All text pairs pass. `border` is about 1.3 to 1.5 against `bg`: it is a separator only; controls are also identified by fill, shape or label, never by border alone.

**Environment colours** (connection bar and status bar): dev `accent`, test `warn`, prod `danger`, custom from the swatch set. The environment name is always written as text next to the colour.

**Connection swatches** (8, used as small dots and fills with text labels): red, orange, amber, green, teal, blue, violet, pink. Chosen to be distinct from one another in both themes. Their contrast as fills is not required because meaning is never carried by them alone.

**Chart palette** (categorical, 8): taken from the swatches, in an order that separates adjacent hues. Charts also use shape, labels or direct legends, so colour is not the only cue. A colour-blind simulation check is a Phase 6 task.

**Selection and focus**: selection fill is `accent` at 18% over the surface; focus ring is 2 px `accent` with 2 px offset.

## 3. Typography

| Role | Font | Size / weight |
|---|---|---|
| UI | system UI font stack (San Francisco, Segoe UI, Roboto, Cantarell) | 13 / 400, 13 / 600 for labels |
| Small | same | 12 / 400 |
| Heading | same | 15 / 600 (panel titles), 18 / 600 (dialogs) |
| Code and grid | bundled "JetBrains Mono" if it is permitted by its licence, else system mono | 13 to 14 |

System fonts keep the install small and start fast. Numbers in the grid use tabular figures.

## 4. Space, shape, motion

- Spacing scale (px): 2, 4, 6, 8, 12, 16, 24, 32. Row height 28 (tree), 24 (grid, compact) or 28 (comfortable).
- Radius: 4 (inputs, buttons), 6 (cards, menus), 8 (dialogs).
- Elevation: borders plus a soft shadow for menus and dialogs only.
- Motion: 120 ms ease-out for open and close; no motion on data updates; none at all with reduced motion.

## 5. Components

Built from shadcn/ui on Radix and restyled with these tokens; each has a story page in the dev gallery.

| Group | Components |
|---|---|
| Actions | Button (primary, secondary, ghost, danger), IconButton (always with label), SplitButton, Toggle, Shortcut hint |
| Inputs | TextField, NumberField, PasswordField, Select, Combobox, Checkbox, Switch, RadioGroup, SegmentedControl, FilePicker, ColorSwatchPicker |
| Navigation | Rail, Tabs (preview and pinned styles), Tree (virtual), Breadcrumb, CommandPalette, ContextMenu, Menu |
| Surfaces | Panel, ResizableSplit, Dialog, Drawer, Popover, Tooltip, Toast |
| Feedback | Skeleton, Spinner (small only), ProgressBar, Banner (info, warn, danger), EmptyState, ErrorState |
| Data | DataGrid (canvas), CellViewer, KeyValueTable, DiffList, StepList |
| Code | CodeEditor, SqlBlock (read-only with actions), Markdown (no raw HTML) |
| Domain | ConnectionBadge, EnvironmentBar, AccessModeLock, TunnelDot, PlanDialog, ApprovalCard, TaskRow |

## 6. Icons

Lucide icon set (open source). Database types use a neutral monogram badge drawn by us (two letters on a tinted square) instead of vendor logos, to avoid trademark and asset questions. Vendor logos may be added later only where their brand rules allow.

## 7. Content style

- Sentence case. Verbs on buttons ("Drop table orders", not "OK").
- Error text says what happened, why, and what to try; the technical detail sits behind "Details".
- No jargon where a plain word exists; database terms stay as the database spells them.
- All strings come from the message catalog.

## 8. Dark and light switching

Theme follows the OS by default; the user can fix it. Tokens swap through a `data-theme` attribute on the root; components never hard-code a colour. The editor and grid read the same tokens.

## 9. Governance

- A new colour or size must be added to the tokens first.
- A lint rule bans hex colours and raw pixel colours in component files.
- Screenshot review of the gallery in both themes before each phase closes.
