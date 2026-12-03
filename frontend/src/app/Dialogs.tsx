import { useMemo } from 'react'
import { Dialog } from '../components/Dialog'
import { PromptDialog } from '../components/PromptDialog'
import { Palette } from '../features/palette/Palette'
import { SaveQueryDialog } from '../features/history/SaveQueryDialog'
import { SettingsDialog } from '../features/settings/SettingsDialog'
import { useUi, type Dialog as DialogState } from '../state/ui'
import { ConnectionDialog } from '../features/connections/ConnectionDialog'
import { TrustDialog } from '../features/connections/TrustPrompt'
import { ApprovalsDialog, ProvidersDialog, SentDialog } from '../features/ai/AiDialogs'

export function Dialogs() {
  const dialog = useUi((s) => s.dialog)
  const close = useUi((s) => s.closeDialog)
  switch (dialog.kind) {
    case 'none': return null
    case 'connection': return <ConnectionDialog editId={dialog.editId} copyOf={dialog.copyOf ?? null} groupId={dialog.groupId} database={dialog.database} typeId={dialog.typeId} />
    case 'palette': return <Palette />
    case 'settings': return <SettingsDialog page={dialog.page} />
    case 'prompt': return <PromptDialog d={dialog} onClose={close} />
    case 'save-query': return <SaveQueryDialog d={dialog} onClose={close} />
    case 'ai-providers': return <ProvidersDialog />
    case 'approvals': return <ApprovalsDialog />
    case 'sent': return <SentDialog messageId={dialog.messageId} />
    case 'trust': return <TrustDialog hostKey={dialog.hostKey} connectionId={dialog.connectionId} onTrusted={dialog.onTrusted} />
    case 'cell': return <CellViewer d={dialog} onClose={close} />
    case 'confirm': return <Confirm d={dialog} onClose={close} />
  }
}

function Confirm({ d, onClose }: { d: Extract<DialogState, { kind: 'confirm' }>; onClose: () => void }) {
  return (
    <Dialog title={d.title} onClose={onClose} footer={<>
      <button className="btn" onClick={onClose}>Cancel</button>
      <button className="btn danger" autoFocus onClick={() => { onClose(); d.onConfirm() }}>{d.action}</button>
    </>}>
      <pre className="mono" style={{ whiteSpace: 'pre-wrap', margin: 0 }}>{d.body}</pre>
    </Dialog>
  )
}

function CellViewer({ d, onClose }: { d: Extract<DialogState, { kind: 'cell' }>; onClose: () => void }) {
  const pretty = useMemo(() => { try { return JSON.stringify(JSON.parse(d.text), null, 2) } catch { return d.text } }, [d.text])
  return (
    <Dialog title={d.title} onClose={onClose} footer={<>
      <button className="btn" onClick={() => { void navigator.clipboard.writeText(d.text).catch(() => undefined) }}>Copy</button>
      <button className="btn primary" onClick={onClose}>Close</button>
    </>}>
      {d.note && <p className="banner warn" data-testid="cell-note">{d.note}</p>}
      <pre className="mono" data-testid="cell-text" style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word', margin: 0, maxHeight: '50vh', overflow: 'auto' }} tabIndex={0}>{pretty}</pre>
    </Dialog>
  )
}
