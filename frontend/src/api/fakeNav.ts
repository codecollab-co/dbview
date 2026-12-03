// The in-memory core has no catalogs, groups or saved queries; lists are empty and writes say so, like a core without the feature.
import { CoreError, ErrorCode } from './types'
import type { NavApi } from './nav'

const no = (): Promise<never> => Promise.reject(new CoreError({ code: ErrorCode.NotSupported, message: 'This needs the real core; the in-memory test core does not have it.' }))
const none = () => Promise.resolve([])

export const unsupportedNav: NavApi = {
  listCatalogs: none, listSchemaItems: none, listCatalogSchemas: none, listObjectsIn: none, getTableInfo: no, getDdl: no,
  searchObjects: () => Promise.resolve({ matches: [], truncated: false }),
  listGroups: none, saveGroup: no, deleteGroup: no, setGroupCollapsed: no, moveItems: no, setConnectionColor: no, duplicateConnection: no,
  listSavedQueries: none, saveQuery: no, renameSavedQuery: no, moveSavedQuery: no, deleteSavedQuery: no,
  searchHistory: () => Promise.resolve({ items: [] }),
  listShortcuts: none, setShortcut: no, resetShortcuts: none, listEditorSettings: none, setEditorSetting: no, resetEditorSettings: none,
  pageSizeOptions: () => Promise.resolve([50, 100, 200, 500, 1000, 2000, 5000]),
  getAppInfo: () => Promise.resolve({ version: 'fake', commit: '', contractVersion: '', os: '', arch: '', dataDir: '' }),
}
