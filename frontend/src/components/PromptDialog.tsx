import { useId, useState } from 'react'
import { errorMessage } from '../api/types'
import type { Dialog as DialogState } from '../state/ui'
import { Dialog } from './Dialog'

type Prompt = Extract<DialogState, { kind: 'prompt' }>

/** One text field and an optional tick box. `onSubmit` returns an error text to keep the dialog open, or null to close it. */
export function PromptDialog({ d, onClose }: { d: Prompt; onClose: () => void }) {
  const [value, setValue] = useState(d.initial)
  const [flag, setFlag] = useState(d.flag?.initial ?? false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const id = useId()
  const empty = !d.optional && value.trim() === ''
  const submit = async () => {
    if (empty || busy) return
    setBusy(true)
    try {
      const problem = await d.onSubmit(value.trim(), flag)
      if (typeof problem === 'string' && problem !== '') { setError(problem); setBusy(false); return }
      onClose()
    } catch (e) { setError(errorMessage(e)); setBusy(false) }
  }
  return (
    <Dialog title={d.title} onClose={onClose} footer={<>
      <button className="btn" onClick={onClose}>Cancel</button>
      <button className="btn primary" disabled={empty || busy} onClick={() => void submit()}>{d.action}</button>
    </>}>
      <form onSubmit={(e) => { e.preventDefault(); void submit() }}>
        <div className="field">
          <label htmlFor={id}>{d.label}</label>
          <input id={id} className="input" autoFocus value={value} spellCheck={false} aria-invalid={error !== ''} aria-describedby={`${id}-msg`} onChange={(e) => { setValue(e.target.value); setError('') }} onFocus={(e) => e.currentTarget.select()} />
          <div id={`${id}-msg`}>{error ? <span className="field-error" role="alert">{error}</span> : d.hint ? <span className="muted">{d.hint}</span> : null}</div>
        </div>
        {d.flag && <label className="check" style={{ marginTop: 8 }}><input type="checkbox" checked={flag} onChange={(e) => setFlag(e.target.checked)} /> {d.flag.label}</label>}
      </form>
    </Dialog>
  )
}
