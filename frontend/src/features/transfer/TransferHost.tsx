import { ExportWizard } from './ExportWizard'
import { GenerateDialog } from './GenerateDialog'
import { ImportWizard } from './ImportWizard'
import { RunFileDialog } from './RunFileDialog'
import { useTransfer } from './store'

/** Mounted once in the shell: draws whichever transfer dialog is open. */
export function TransferHost() {
  const d = useTransfer((s) => s.dialog)
  switch (d.kind) {
    case 'none': return null
    case 'export': return <ExportWizard connectionId={d.connectionId} source={d.source} {...(d.format ? { format: d.format } : {})} />
    case 'import': return <ImportWizard connectionId={d.connectionId} table={d.table} {...(d.path ? { path: d.path } : {})} />
    case 'generate': return <GenerateDialog connectionId={d.connectionId} table={d.table} />
    case 'run-file': return <RunFileDialog connectionId={d.connectionId} {...(d.schema ? { schema: d.schema } : {})} />
  }
}
