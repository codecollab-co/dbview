// The little markdown the chat needs: text and fenced code. Nothing else is interpreted, and nothing is HTML.
export type Piece = { readonly kind: 'text'; readonly text: string } | { readonly kind: 'code'; readonly lang: string; readonly text: string }

export function splitFences(src: string): readonly Piece[] {
  const out: Piece[] = []
  const re = /```([\w-]*)\n([\s\S]*?)(?:```|$)/g
  let at = 0
  for (const m of src.matchAll(re)) {
    if (m.index > at) out.push({ kind: 'text', text: src.slice(at, m.index) })
    out.push({ kind: 'code', lang: m[1] ?? '', text: (m[2] ?? '').replace(/\n$/, '') })
    at = m.index + m[0].length
  }
  if (at < src.length) out.push({ kind: 'text', text: src.slice(at) })
  return out
}

/** SQL code blocks of an answer (for stored chats, where the core does not send them again). */
export const sqlBlocks = (src: string): readonly string[] =>
  splitFences(src).flatMap((p) => (p.kind === 'code' && (p.lang === '' || p.lang.toLowerCase() === 'sql') ? [p.text] : []))
