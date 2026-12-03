import type { CoreError } from '../api/types'

export function Skeleton({ rows = 4, width = '80%' }: { rows?: number; width?: string }) {
  return (
    <div role="status" aria-label="Loading" style={{ display: 'grid', gap: 8, padding: 12 }}>
      {Array.from({ length: rows }, (_, i) => <div key={i} className="skeleton" style={{ width: i % 2 ? '60%' : width }} />)}
    </div>
  )
}

export type EmptyStateProps = { title: string; hint?: string; action?: { label: string; onClick: () => void } }
export function EmptyState({ title, hint, action }: EmptyStateProps) {
  return (
    <div className="state">
      <strong>{title}</strong>
      {hint && <span>{hint}</span>}
      {action && <button className="btn primary" onClick={action.onClick}>{action.label}</button>}
    </div>
  )
}

export type ErrorStateProps = { error: CoreError | { message: string; hint?: string; code?: string; detail?: string }; onRetry?: () => void; extra?: React.ReactNode }
export function ErrorState({ error, onRetry, extra }: ErrorStateProps) {
  const detail = 'detail' in error ? error.detail : undefined
  return (
    <div className="state" role="alert">
      <strong>{error.message}</strong>
      {error.hint && <span>{error.hint}</span>}
      {(error.code || detail) && (
        <details><summary>Details</summary><span className="mono">{[error.code, detail].filter(Boolean).join(' · ')}</span></details>
      )}
      <div style={{ display: 'flex', gap: 8 }}>
        {onRetry && <button className="btn" onClick={onRetry}>Retry</button>}
        {extra}
        <button className="btn ghost" onClick={() => { void navigator.clipboard.writeText(`${error.code ?? ''} ${error.message} ${detail ?? ''}`).catch(() => undefined) }}>Copy details</button>
      </div>
    </div>
  )
}
