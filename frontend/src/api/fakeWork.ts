// The in-memory core has none of the working-side calls; each one says so, like a core without the feature.
import { CoreError, ErrorCode } from './types'
import type { WorkApi } from './work'

const no = (): Promise<never> => Promise.reject(new CoreError({ code: ErrorCode.NotSupported, message: 'This needs the real core; the in-memory test core does not have it.' }))

export const unsupportedWork: WorkApi = {
  countRows: no, cancelCount: no, columnValues: no, buildTableWhere: no, setScope: no, getCellValue: no, formatSql: no, explain: no,
  openEdit: no, setEditKey: no, stage: no, unstage: no, previewEdit: no, commitEdit: no, discardEdit: () => Promise.resolve(),
  copyAs: no, txnStatus: no, txnSetManual: no, txnBegin: no, txnCommit: no, txnRollback: no,
  tableMeta: no, renameChat: no, getUsage: no,
}
