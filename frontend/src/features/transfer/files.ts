// Where files come from. The desktop window has native dialogs; the browser adapter used in tests and the dev server has none,
// so there the person types the path (on the machine that runs DBView).
import type { Api } from '../../api/types'

export const canBrowse = (api: Api): boolean => api.name === 'wails'

type Filter = { readonly name: string; readonly pattern: string }

export async function browseOpen(title: string, filters: readonly Filter[] = []): Promise<string | null> {
  const { Dialogs } = await import('@wailsio/runtime')
  const r = await Dialogs.OpenFile({ Title: title, CanChooseFiles: true, CanChooseDirectories: false, Filters: filters.map((f) => ({ DisplayName: f.name, Pattern: f.pattern })) })
  return typeof r === 'string' && r !== '' ? r : null
}

export async function browseSave(title: string, filename: string): Promise<string | null> {
  const { Dialogs } = await import('@wailsio/runtime')
  const r = await Dialogs.SaveFile({ Title: title, Filename: filename, CanCreateDirectories: true })
  return r !== '' ? r : null
}

/** The folder of a path, for "show in folder". Handles both separators. */
export const dirOf = (p: string): string => p.replace(/[\\/][^\\/]*$/, '') || '/'

/** Shows the file in the system file manager on the desktop; elsewhere copies the path so it can be pasted. Returns what happened. */
export async function revealPath(api: Api, path: string): Promise<'opened' | 'copied'> {
  if (canBrowse(api)) {
    const { Browser } = await import('@wailsio/runtime')
    await Browser.OpenURL(new URL(`file://${encodeURI(dirOf(path))}`))
    return 'opened'
  }
  await navigator.clipboard.writeText(path)
  return 'copied'
}
