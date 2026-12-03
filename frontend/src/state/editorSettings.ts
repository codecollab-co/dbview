// The 17 editor options (SettingsService.ListEditorSettings), shared by the Editor settings page and anything that wants a value.
import { create } from 'zustand'
import type { SettingEntry } from '../api/nav'
import { errorMessage } from '../api/types'
import { getApi } from './api'

export const EDITOR_SETTINGS_CHANGED = 'dbview:editor-settings'

type State = {
  readonly entries: readonly SettingEntry[]
  readonly status: { readonly kind: 'idle' } | { readonly kind: 'loading' } | { readonly kind: 'error'; readonly message: string } | { readonly kind: 'ready' }
  readonly load: () => Promise<void>
  /** Saves one option; returns the core's error text, or null. */
  readonly set: (key: string, value: string) => Promise<string | null>
  readonly reset: (key?: string) => Promise<string | null>
}

export const useEditorSettings = create<State>((set) => {
  const apply = (entries: readonly SettingEntry[]) => { set({ entries, status: { kind: 'ready' } }); window.dispatchEvent(new Event(EDITOR_SETTINGS_CHANGED)) }
  return {
    entries: [],
    status: { kind: 'idle' },
    load: async () => {
      set({ status: { kind: 'loading' } })
      try { set({ entries: await getApi().nav.listEditorSettings(), status: { kind: 'ready' } }) } catch (e) { set({ status: { kind: 'error', message: errorMessage(e) } }) }
    },
    set: async (key, value) => { try { apply(await getApi().nav.setEditorSetting(key, value)); return null } catch (e) { return errorMessage(e) } },
    reset: async (key) => { try { apply(await getApi().nav.resetEditorSettings(key)); return null } catch (e) { return errorMessage(e) } },
  }
})

export const loadEditorSettings = (): Promise<void> => useEditorSettings.getState().load()

/** Value of an option as text, or its default when the list has not loaded. */
export const editorValue = (entries: readonly SettingEntry[], key: string): string => entries.find((e) => e.key === key)?.value ?? ''
