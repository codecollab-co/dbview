import type { ObjectRef } from '../api/types'

const quoteChar = (typeId: string): string => (typeId === 'mysql' || typeId === 'mariadb' ? '`' : '"')
export const quoteIdent = (typeId: string, name: string): string => { const q = quoteChar(typeId); return `${q}${name.replaceAll(q, q + q)}${q}` }

/** `schema.name` as the database wants it written, for "Copy qualified name" and generated SQL. A trigger or index is named after its table's schema. */
export function qualifiedName(typeId: string, ref: Pick<ObjectRef, 'schema' | 'name' | 'catalog'>): string {
  return [ref.schema, ref.name].filter((p) => p !== '').map((p) => quoteIdent(typeId, p)).join('.')
}

/** The name a person types: unquoted when it is plain, quoted when it is not. */
export function plainName(ref: Pick<ObjectRef, 'schema' | 'name'>): string { return ref.schema ? `${ref.schema}.${ref.name}` : ref.name }
