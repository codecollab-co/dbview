import { useRef, useState } from 'react'
import type { Chart, Tile } from '../../api/dashboards'
import { place, toUnits, bottomOf, MIN_H, MIN_W } from './layout'
import { TileCard } from './TileCard'
import type { Run } from './useRuns'
import { useSize } from './useSize'

export const GAP = 8
export const ROW = 56

type Drag = { readonly id: string; readonly mode: 'move' | 'resize'; readonly sx: number; readonly sy: number; readonly origin: Tile }

type Props = {
  readonly tiles: readonly Tile[]
  readonly charts: readonly Chart[]
  readonly runs: Readonly<Record<string, Run | undefined>>
  readonly now: number
  readonly editing: boolean
  readonly chrome?: boolean
  readonly onTiles: (tiles: readonly Tile[]) => void
  readonly onRefresh: (chartId: string) => void
  readonly onOpenChart: (chartId: string) => void
  readonly onPng: (chartId: string) => void
}

/** The 12-column grid. Tiles are placed with absolute positions computed from the container width; in edit mode they drag by the title bar, resize by the corner and move with the arrow keys. */
export function Grid({ tiles, charts, runs, now, editing, chrome = true, onTiles, onRefresh, onOpenChart, onPng }: Props) {
  const [host, size] = useSize<HTMLDivElement>({ w: 1200, h: 600 })
  const [drag, setDrag] = useState<Drag | null>(null)
  const [live, setLive] = useState<readonly Tile[] | null>(null)
  const colW = (size.w - GAP * 11) / 12
  const unitX = colW + GAP
  const unitY = ROW + GAP
  const shown = live ?? tiles
  const height = Math.max(bottomOf(shown) * unitY, 120) + (editing ? 2 * unitY : 0)
  const moved = useRef(false)

  const begin = (t: Tile, mode: Drag['mode']) => (e: React.PointerEvent) => {
    if (!editing || e.button !== 0) return
    if ((e.target as HTMLElement).closest('button, textarea, input')) return
    e.currentTarget.setPointerCapture(e.pointerId)
    moved.current = false
    setDrag({ id: t.id, mode, sx: e.clientX, sy: e.clientY, origin: t })
    setLive(tiles)
  }
  const move = (e: React.PointerEvent) => {
    if (!drag) return
    const { dx, dy } = toUnits(e.clientX - drag.sx, e.clientY - drag.sy, unitX, unitY)
    moved.current = moved.current || dx !== 0 || dy !== 0
    const o = drag.origin
    setLive(place(tiles, drag.id, drag.mode === 'move' ? { x: o.x + dx, y: o.y + dy } : { w: Math.max(MIN_W, o.w + dx), h: Math.max(MIN_H, o.h + dy) }))
  }
  const end = () => {
    if (drag && live && moved.current) onTiles(live)
    setDrag(null)
    setLive(null)
  }
  const key = (t: Tile) => (e: React.KeyboardEvent) => {
    if (!editing || (e.target as HTMLElement).closest('textarea, input')) return
    const d = e.key === 'ArrowLeft' ? [-1, 0] : e.key === 'ArrowRight' ? [1, 0] : e.key === 'ArrowUp' ? [0, -1] : e.key === 'ArrowDown' ? [0, 1] : null
    if (!d) return
    e.preventDefault()
    const [dx = 0, dy = 0] = d
    onTiles(place(tiles, t.id, e.shiftKey ? { w: Math.max(MIN_W, t.w + dx), h: Math.max(MIN_H, t.h + dy) } : { x: t.x + dx, y: t.y + dy }))
  }

  return (
    <div className="dash-grid" ref={host} style={{ height }} role="list" aria-label="Dashboard tiles">
      {shown.map((t) => {
        const x = t.x * unitX
        const y = t.y * unitY
        const w = t.w * colW + (t.w - 1) * GAP
        const h = t.h * ROW + (t.h - 1) * GAP
        const chart = t.kind === 'chart' ? charts.find((c) => c.id === t.chartId) : undefined
        const label = t.kind === 'chart' ? (chart?.name ?? 'Deleted chart') : 'Note'
        return (
          <div key={t.id} role="listitem" className={`dash-tile ${editing ? 'editing' : ''} ${drag?.id === t.id ? 'dragging' : ''}`} style={{ left: x, top: y, width: w, height: h }}
            tabIndex={editing ? 0 : -1} aria-label={editing ? `${label}. Arrow keys move the tile, Shift with arrow keys resizes it.` : undefined}
            onPointerMove={move} onPointerUp={end} onPointerCancel={end} onKeyDown={key(t)} data-testid={`tile-${t.id}`}>
            <TileCard tile={t} chart={chart} run={chart ? runs[chart.id] : undefined} now={now} editing={editing} chrome={chrome}
              onRefresh={() => chart && onRefresh(chart.id)} onOpenChart={() => chart && onOpenChart(chart.id)} onPng={() => chart && onPng(chart.id)}
              onRemove={() => onTiles(tiles.filter((x2) => x2.id !== t.id))}
              onText={(text) => onTiles(tiles.map((x2) => (x2.id === t.id && x2.kind === 'text' ? { ...x2, text } : x2)))}
              onHeadDown={begin(t, 'move')} />
            {editing && <div className="tile-resize" role="presentation" onPointerDown={begin(t, 'resize')} />}
          </div>
        )
      })}
    </div>
  )
}
