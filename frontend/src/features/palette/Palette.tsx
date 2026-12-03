import { useEffect, useMemo, useState } from 'react'
import { asConnectionId, type ObjectKind } from '../../api/types'
import { Dialog } from '../../components/Dialog'
import { bindingOf, formatBinding, useKeys } from '../../app/keys'
import { useConnections } from '../../state/connections'
import { useNavPrefs } from '../../state/navPrefs'
import { useSaved } from '../../state/saved'
import { useUi } from '../../state/ui'
import { useWorkspace } from '../../state/workspace'
import { openObject } from '../explorer/explorerActions'
import { hitLabel } from '../explorer/ServerMatches'
import { KIND_ICON } from '../explorer/NodeIcon'
import { useServerSearch } from '../explorer/serverSearch'
import { arrange, matches, parseQuery, recentTitle, type Entry } from './paletteModel'

export function Palette() {
  const close = useUi((s) => s.closeDialog)
  const conns = useConnections((s) => s.items)
  const { commands, entries: keyEntries } = useKeys()
  const recents = useNavPrefs((s) => s.recents)
  const saved = useSaved()
  const ws = useWorkspace()
  const [raw, setRaw] = useState('')
  const [idx, setIdx] = useState(0)
  const { mode, text } = parseQuery(raw)
  const search = useServerSearch(mode !== 'commands' && mode !== 'saved' && text.length >= 2 ? text : null)
  useEffect(() => { if (saved.status.kind === 'loading') void saved.load() }, [saved])

  const active = ws.tabs.find((t) => t.id === ws.activeId)?.connectionId ?? null
  const all = useMemo<readonly Entry[]>(() => {
    const out: Entry[] = []
    if (mode === 'all' && text === '') {
      for (const r of recents) {
        if (r.kind === 'table') out.push({ id: `r:${r.connectionId}:${r.ref.schema}:${r.ref.name}`, group: 'Recent', title: r.ref.name, detail: r.ref.schema, kind: r.ref.kind, run: () => openObject(asConnectionId(r.connectionId), r.ref, true) })
        else out.push({ id: `r:q:${r.name}`, group: 'Recent', title: recentTitle(r), detail: 'saved query', run: () => { ws.newConsole(conns.find((c) => c.id === r.connectionId)?.id ?? active, r.sql) } })
      }
    }
    if (mode === 'all' || mode === 'commands') {
      for (const c of commands) {
        if (c.palette === false || !matches(c.title, text)) continue
        const b = bindingOf(c, keyEntries)
        out.push({ id: `cmd:${c.id}`, group: 'Commands', title: c.title, ...(b ? { hint: formatBinding(b) } : {}), ...(c.when && !c.when() ? { disabled: true } : {}), run: c.run })
      }
    }
    if (mode === 'all' || mode === 'saved') {
      for (const s of saved.items) {
        if (!matches(s.name, text) && !matches(s.sql, text)) continue
        if (text === '' && mode === 'all') continue
        out.push({ id: `sq:${s.id}`, group: 'Saved queries', title: s.name, detail: s.connectionName ?? 'global', run: () => { ws.newConsole(conns.find((c) => c.id === s.connectionId)?.id ?? active, s.sql) } })
      }
    }
    if (mode === 'all' || mode === 'objects') {
      if (search.kind === 'ready') for (const [i, h] of search.hits.entries()) out.push({ id: `obj:${i}:${h.connectionId}:${h.match.schema}:${h.match.name}:${h.match.column ?? ''}`, group: 'Objects', title: hitLabel(h), kind: h.match.kind, detail: `${h.connectionName} · ${[h.match.catalog, h.match.schema].filter(Boolean).join('.')}`, run: () => openObject(h.connectionId, h.match, true) })
    }
    if (mode === 'all') for (const c of conns) if (matches(`console ${c.name}`, text)) out.push({ id: `conn:${c.id}`, group: 'Connections', title: `New console on ${c.name}`, run: () => { ws.newConsole(c.id) } })
    return out
  }, [mode, text, commands, keyEntries, recents, saved.items, search, conns, ws, active])
  const shown = arrange(all, text)
  const at = shown[Math.min(idx, shown.length - 1)]
  const choose = (e: Entry | undefined) => { if (e && !e.disabled) { close(); setTimeout(e.run, 0) } }
  const status = search.kind === 'loading' ? 'Searching the server…' : ''
  return (
    <Dialog title="Command palette" hideTitle onClose={close} className="palette">
      <input className="palette-input" role="combobox" aria-expanded aria-controls="palette-list" aria-activedescendant={at ? `pal-${at.id}` : undefined}
        aria-label="Type a command" placeholder="Commands, tables, columns, saved queries…  (> commands, @ objects, / saved)" autoFocus value={raw} onChange={(e) => { setRaw(e.target.value); setIdx(0) }}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown') { e.preventDefault(); setIdx((i) => Math.min(shown.length - 1, i + 1)) }
          else if (e.key === 'ArrowUp') { e.preventDefault(); setIdx((i) => Math.max(0, i - 1)) }
          else if (e.key === 'Enter') { e.preventDefault(); choose(at) }
        }} />
      <ul id="palette-list" role="listbox" aria-label="Results">
        {shown.length === 0 && <li className="muted" role="option" aria-selected={false}>{status || `Nothing matches “${text}”.`}</li>}
        {shown.map((e, i) => (
          <li key={e.id} id={`pal-${e.id}`} role="option" aria-selected={e === at} aria-disabled={e.disabled ? true : undefined} data-group={e.group}
            style={e.disabled ? { color: 'var(--muted)' } : undefined} onMouseEnter={() => setIdx(i)} onClick={() => choose(e)}>
            <span style={{ display: 'flex', gap: 8, minWidth: 0, alignItems: 'center' }}>
              {e.kind && <Kind kind={e.kind} />}
              <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{e.title}</span>
              {e.detail && <span className="muted" style={{ fontSize: 11, whiteSpace: 'nowrap' }}>{e.detail}</span>}
            </span>
            <span style={{ display: 'flex', gap: 8, alignItems: 'center' }}><span className="muted" style={{ fontSize: 11 }}>{e.group === 'Commands' ? '' : e.group}</span>{e.hint && <kbd>{e.hint}</kbd>}</span>
          </li>
        ))}
      </ul>
      <div className="sr-only" role="status">{status}</div>
    </Dialog>
  )
}

function Kind({ kind }: { kind: ObjectKind }) {
  const I = KIND_ICON[kind]
  return <I size={14} aria-hidden />
}
