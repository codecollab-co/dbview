// Post-processes the Wails generator output in frontend/src/bindings.
// The generator writes TypeScript `enum`s, which `erasableSyntaxOnly` forbids and the UI style
// (const objects, see 05-frontend-lld.md) avoids. Each enum becomes a const object plus a union type.
import { readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const root = process.argv[2] ?? 'frontend/src/bindings'
const enumRe = /export enum (\w+) \{([\s\S]*?)\n\};/g

function* files(dir) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) yield* files(p)
    else if (p.endsWith('.ts')) yield p
  }
}

let changed = 0
for (const file of files(root)) {
  const src = readFileSync(file, 'utf8')
  const out = src.replace(enumRe, (_all, name, body) => {
    const members = body.replace(/^(\s*)([\w$]+) = (.*),$/gm, '$1$2: $3,')
    return `export const ${name} = {${members}\n} as const;\nexport type ${name} = (typeof ${name})[keyof typeof ${name}];`
  })
  if (out !== src) {
    writeFileSync(file, out)
    changed++
  }
}
console.log(`bindings-post: rewrote enums in ${changed} file(s)`)
