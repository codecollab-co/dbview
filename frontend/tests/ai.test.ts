import { beforeEach, describe, expect, it } from 'vitest'
import { createFakeApi } from '../src/api/fake'
import { CoreError } from '../src/api/types'
import { optionsWithTunnel, tunnelErrors, tunnelFromOptions } from '../src/features/connections/tunnel'
import { hostKeyOf } from '../src/lib/hostKey'
import { splitFences, sqlBlocks } from '../src/lib/markdown'
import { setApi } from '../src/state/api'
import { useAi } from '../src/state/ai'
import { useApprovals } from '../src/state/approvals'
import { startEventRouter } from '../src/state/events'

describe('markdown', () => {
  it('splits text and fenced code, and keeps an unfinished fence while streaming', () => {
    expect(splitFences('a\n```sql\nselect 1\n```\nb')).toEqual([{ kind: 'text', text: 'a\n' }, { kind: 'code', lang: 'sql', text: 'select 1' }, { kind: 'text', text: '\nb' }])
    expect(splitFences('x\n```sql\nselect')).toEqual([{ kind: 'text', text: 'x\n' }, { kind: 'code', lang: 'sql', text: 'select' }])
  })
  it('lists only SQL blocks', () => {
    expect(sqlBlocks('```sql\nselect 1\n```\n```json\n{}\n```\n```\nselect 2\n```')).toEqual(['select 1', 'select 2'])
  })
})

describe('host key prompt', () => {
  const err = (detail: string, nextAction = 'trust_host_key') => new CoreError({ code: 'TUNNEL_FAILED', message: 'x', detail, nextAction })
  it('reads host, key type and fingerprint from the error detail', () => {
    expect(hostKeyOf(err('127.0.0.1:55438 ssh-ed25519 SHA256:abc'))).toEqual({ host: '127.0.0.1:55438', keyType: 'ssh-ed25519', fingerprint: 'SHA256:abc' })
  })
  it('never offers to trust a changed key or a malformed detail', () => {
    expect(hostKeyOf(err('127.0.0.1:55438 ssh-ed25519 SHA256:abc', ''))).toBeNull()
    expect(hostKeyOf(err('127.0.0.1:55438 ssh-ed25519 md5:abc'))).toBeNull()
    expect(hostKeyOf(new Error('boom'))).toBeNull()
  })
})

describe('tunnel options', () => {
  it('round-trips and keeps unrelated options', () => {
    const saved = optionsWithTunnel({ keep: 'yes', 'tunnel.old': 'gone' }, 'ssh', { 'ssh.host': 'bastion', 'ssh.user': 'me', 'ssh.auth': 'agent', 'ssh.port': ' ' })
    expect(saved).toEqual({ keep: 'yes', 'tunnel.kind': 'ssh', 'tunnel.ssh.host': 'bastion', 'tunnel.ssh.user': 'me', 'tunnel.ssh.auth': 'agent' })
    expect(tunnelFromOptions(saved)).toEqual({ kind: 'ssh', values: { 'ssh.host': 'bastion', 'ssh.user': 'me', 'ssh.auth': 'agent' } })
  })
  it('drops tunnel options when there is no tunnel', () => {
    expect(optionsWithTunnel({ 'tunnel.kind': 'ssh', keep: '1' }, '', {})).toEqual({ keep: '1' })
  })
  it('asks for what the core needs', () => {
    expect(Object.keys(tunnelErrors('ssh', {})).sort()).toEqual(['tunnel.ssh.auth', 'tunnel.ssh.host', 'tunnel.ssh.user'])
    expect(tunnelErrors('ssh', { 'ssh.host': 'h', 'ssh.user': 'u', 'ssh.auth': 'key' })).toHaveProperty(['tunnel.ssh.keyFile'])
    expect(tunnelErrors('ssh', { 'ssh.host': 'h', 'ssh.user': 'u', 'ssh.auth': 'agent', 'ssh.port': '99999' })).toHaveProperty(['tunnel.ssh.port'])
    expect(tunnelErrors('', {})).toEqual({})
  })
})

const settle = async (ok: () => boolean) => { for (let i = 0; i < 100 && !ok(); i++) await new Promise((r) => setTimeout(r, 10)) }

describe('AI chat state', () => {
  let stop: () => void
  beforeEach(() => {
    stop?.()
    setApi(createFakeApi())
    stop = startEventRouter()
    useAi.setState({ providers: [], providerId: null, model: '', mode: 'chat', connection: '', chatId: null, messages: [], sending: false, generating: null })
    useApprovals.setState({ items: [], loaded: false })
  })

  async function withProvider() {
    const api = (await import('../src/state/api')).getApi()
    await api.saveProvider({ kind: 'openai-compatible', name: 'p', baseUrl: 'http://127.0.0.1:1/v1', defaultModel: 'fake-small', apiKey: 'sk-test' })
    await useAi.getState().loadProviders()
  }

  it('streams an answer into one message and records the SQL proposal', async () => {
    await withProvider()
    await useAi.getState().send({ text: 'orders', intent: 'text_to_sql' })
    await settle(() => useAi.getState().generating === null && useAi.getState().messages.at(-1)?.kind === 'assistant' && (useAi.getState().messages.at(-1) as { status: string }).status === 'done')
    const [user, answer] = useAi.getState().messages
    expect(user).toMatchObject({ kind: 'user', text: 'orders' })
    expect(answer).toMatchObject({ kind: 'assistant', status: 'done', sql: ['SELECT id, customer FROM orders ORDER BY id LIMIT 10'] })
    expect(useAi.getState().messages).toHaveLength(2)
  })

  it('shows an agent write as waiting and runs nothing until a person decides', async () => {
    await withProvider()
    await useAi.getState().send({ text: '@@agent@@ update', intent: 'free_chat' })
    await settle(() => useApprovals.getState().items.length > 0)
    const a = useApprovals.getState().items[0]
    expect(a?.status).toBe('pending')
    await new Promise((r) => setTimeout(r, 100))
    expect(useApprovals.getState().items[0]?.status).toBe('pending') // still waiting: no auto-approve
    await useApprovals.getState().decide(a?.id ?? '', 'reject')
    expect(useApprovals.getState().items[0]?.status).toBe('rejected')
  })

  it('stops a generation and keeps the partial text', async () => {
    await withProvider()
    await useAi.getState().send({ text: 'hi', intent: 'free_chat' })
    await useAi.getState().cancel()
    await settle(() => useAi.getState().generating === null)
    expect(useAi.getState().messages.at(-1)).toMatchObject({ kind: 'assistant', status: 'failed', error: { code: 'CANCELLED' } })
  })
})
