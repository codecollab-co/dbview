// What the cell viewer can show for a value: text, JSON, XML, an image or a hex dump. Pure, so it is testable.
export type ViewKind = 'text' | 'json' | 'xml' | 'image' | 'hex'

const strip = (hex: string): string => hex.replace(/^\\x/, '')

export function hexToBytes(hex: string): Uint8Array {
  const h = strip(hex)
  const out = new Uint8Array(Math.floor(h.length / 2))
  for (let i = 0; i < out.length; i++) out[i] = parseInt(h.slice(i * 2, i * 2 + 2), 16)
  return out
}

const SIGNATURES: readonly { readonly mime: string; readonly hex: string }[] = [
  { mime: 'image/png', hex: '89504e470d0a1a0a' }, { mime: 'image/jpeg', hex: 'ffd8ff' }, { mime: 'image/gif', hex: '474946383' },
  { mime: 'image/webp', hex: '52494646' }, { mime: 'image/bmp', hex: '424d' },
]
/** The image type of a binary value from its first bytes; null when it is not one the viewer draws. */
export function imageMime(hex: string): string | null {
  const h = strip(hex).toLowerCase()
  const hit = SIGNATURES.find((s) => h.startsWith(s.hex))
  if (!hit) return null
  return hit.mime === 'image/webp' && h.slice(16, 24) !== '57454250' ? null : hit.mime
}

/** `offset  hex bytes  ascii`, 16 bytes a line, like a hex editor. */
export function hexDump(hex: string, maxBytes = 4096): string {
  const bytes = hexToBytes(hex)
  const lines: string[] = []
  for (let off = 0; off < Math.min(bytes.length, maxBytes); off += 16) {
    const row = bytes.subarray(off, Math.min(off + 16, bytes.length, maxBytes))
    const h = [...row].map((b) => b.toString(16).padStart(2, '0')).join(' ').padEnd(47, ' ')
    const a = [...row].map((b) => (b >= 32 && b < 127 ? String.fromCharCode(b) : '.')).join('')
    lines.push(`${off.toString(16).padStart(8, '0')}  ${h}  ${a}`)
  }
  return lines.join('\n')
}

export const looksLikeXml = (t: string): boolean => /^\s*<(\?xml|[A-Za-z_!])/.test(t) && /<\/?[A-Za-z_][^>]*>\s*$/.test(t)

export function prettyJson(t: string): string | null {
  try { return JSON.stringify(JSON.parse(t), null, 2) } catch { return null }
}

/** Indents XML by nesting depth; text inside an element stays on its line. It does not validate. */
export function prettyXml(t: string): string {
  const tokens = t.replace(/>\s+</g, '><').match(/<[^>]+>|[^<]+/g) ?? [t]
  const out: string[] = []
  let depth = 0
  let inline = false // the last line is an opening tag with its text, so the closing tag joins it
  for (const tok of tokens) {
    if (!tok.startsWith('<')) { if (out.length > 0) { out[out.length - 1] += tok.trim(); inline = true } else out.push(tok); continue }
    if (tok.startsWith('</')) {
      depth = Math.max(0, depth - 1)
      if (inline) out[out.length - 1] += tok
      else out.push('  '.repeat(depth) + tok)
      inline = false
      continue
    }
    out.push('  '.repeat(depth) + tok)
    inline = false
    if (!tok.startsWith('<?') && !tok.startsWith('<!') && !tok.endsWith('/>')) depth++
  }
  return out.join('\n')
}

/** Views that fit a value, the best first. `text` is the whole value (bytes as `\x` hex). */
export function viewsFor(kind: string, text: string): readonly ViewKind[] {
  if (kind === 'bytes') return [...(imageMime(text) ? (['image'] as const) : []), 'hex', 'text']
  const out: ViewKind[] = []
  if (kind === 'json' || prettyJson(text) !== null && /^\s*[[{]/.test(text)) out.push('json')
  if (looksLikeXml(text)) out.push('xml')
  out.push('text')
  return out
}
