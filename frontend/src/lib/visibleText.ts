// Text that an agent wrote and a person must read before approving it: characters that can redraw or reorder
// what is shown are written out (\x1b, \u{202e}) instead of being drawn. Keep in step with approval.Escape in the backend.
const HIDDEN = /[\p{Cc}\p{Cf}\u2028\u2029]/gu

const isKept = (ch: string): boolean => ch === '\n' || ch === '\t'

/** True when `escapeHidden` would change the text. */
export const hasHidden = (text: string): boolean => escapeHidden(text) !== text

export function escapeHidden(text: string): string {
  return text.replace(HIDDEN, (ch) => {
    if (isKept(ch)) return ch
    const code = ch.codePointAt(0) ?? 0
    return code < 0x100 ? `\\x${code.toString(16).padStart(2, '0')}` : `\\u{${code.toString(16)}}`
  })
}
