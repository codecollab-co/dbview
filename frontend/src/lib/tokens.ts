// Reads the CSS design tokens for canvas and editor drawing (the only colour source is styles/tokens.css).
export type TokenSet = {
  readonly bg: string; readonly surface: string; readonly raised: string; readonly border: string; readonly text: string
  readonly muted: string; readonly accent: string; readonly accentText: string; readonly ok: string; readonly warn: string; readonly danger: string
  readonly dark: boolean
}

export function readTokens(root: HTMLElement = document.documentElement): TokenSet {
  const cs = getComputedStyle(root)
  // The CSS minifier shortens six-digit hex to three digits; the editor theme needs 6 digits.
  const v = (n: string) => cs.getPropertyValue(n).trim().replace(/^#([0-9a-f])([0-9a-f])([0-9a-f])$/i, '#$1$1$2$2$3$3')
  return {
    bg: v('--bg'), surface: v('--surface'), raised: v('--raised'), border: v('--border'), text: v('--text'), muted: v('--muted'),
    accent: v('--accent'), accentText: v('--accent-text'), ok: v('--ok'), warn: v('--warn'), danger: v('--danger'),
    dark: cs.colorScheme.includes('dark'),
  }
}

/** Calls `fn` when the theme attribute or the OS colour scheme changes. */
export function onThemeChange(fn: () => void): () => void {
  const mo = new MutationObserver(fn)
  mo.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
  const mq = matchMedia('(prefers-color-scheme: dark)')
  mq.addEventListener('change', fn)
  return () => { mo.disconnect(); mq.removeEventListener('change', fn) }
}

export function applyTheme(choice: 'system' | 'light' | 'dark'): void {
  if (choice === 'system') document.documentElement.removeAttribute('data-theme')
  else document.documentElement.setAttribute('data-theme', choice)
}
