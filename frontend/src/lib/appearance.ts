// Accent colour, interface font and language: what Settings > Appearance offers. The colour values live in styles/tokens.css
// (`:root[data-accent="..."]`); this file only names them. Applied as attributes and one CSS variable on the root element.
export const ACCENTS = ['blue', 'violet', 'teal', 'green', 'orange', 'pink', 'red', 'amber'] as const
export type Accent = (typeof ACCENTS)[number]

export const FONTS = {
  system: { label: 'System', stack: null },
  neutral: { label: 'Neutral sans', stack: '"Helvetica Neue", Arial, "Liberation Sans", sans-serif' },
  humanist: { label: 'Humanist sans', stack: '"Avenir Next", "Segoe UI", Candara, "Gill Sans", sans-serif' },
  serif: { label: 'Serif', stack: 'Georgia, "Iowan Old Style", "Times New Roman", serif' },
  mono: { label: 'Monospace', stack: 'var(--font-mono)' },
} as const satisfies Record<string, { label: string; stack: string | null }>
export type FontId = keyof typeof FONTS

/** Only English is built. The choice is kept so a translation can be added without changing the saved settings. */
export const LANGUAGES = { en: 'English' } as const
export type LanguageId = keyof typeof LANGUAGES

/** `dim`: the softer variant of the dark theme ("Dark Dimmed"). It has no effect in the light theme. */
export type Appearance = { readonly accent: Accent; readonly font: FontId; readonly language: LanguageId; readonly dim: boolean }
export const DEFAULT_APPEARANCE: Appearance = { accent: 'blue', font: 'system', language: 'en', dim: false }

export function applyAppearance(a: Appearance, root: HTMLElement = document.documentElement): void {
  if (a.accent === 'blue') root.removeAttribute('data-accent')
  else root.setAttribute('data-accent', a.accent)
  const stack = FONTS[a.font].stack
  if (stack) root.style.setProperty('--font-ui', stack)
  else root.style.removeProperty('--font-ui')
  if (a.dim) root.setAttribute('data-dim', '')
  else root.removeAttribute('data-dim')
  root.setAttribute('lang', a.language)
}
