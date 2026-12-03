// An OpenAI-compatible server on loopback, so the AI specs run the real backend against a model we control.
// A prompt containing "@@hang@@" never answers; "@@agent@@" asks the agent to run a write (until a tool result arrives);
// anything else gets a fenced SQL answer in four slow chunks, so a test can see it stream.
import { createServer, type IncomingMessage, type Server } from 'node:http'
import type { AddressInfo } from 'node:net'

export type FakeModel = {
  readonly url: string
  readonly requests: { readonly auth: string; readonly body: string }[]
  readonly close: () => Promise<void>
}

const read = (req: IncomingMessage): Promise<string> => new Promise((resolve) => { let s = ''; req.on('data', (c: Buffer) => { s += c.toString() }); req.on('end', () => resolve(s)) })
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

export async function startFakeModel(): Promise<FakeModel> {
  const requests: { auth: string; body: string }[] = []
  const server: Server = createServer((req, res) => {
    void (async () => {
      const body = await read(req)
      requests.push({ auth: req.headers.authorization ?? '', body })
      if (req.url?.endsWith('/models')) { res.setHeader('content-type', 'application/json'); res.end('{"data":[{"id":"gpt-x"},{"id":"gpt-y"}]}'); return }
      res.setHeader('content-type', 'text/event-stream')
      const send = (o: unknown) => res.write(`data: ${JSON.stringify(o)}\n\n`)
      if (body.includes('@@agent@@') && !body.includes('"role":"tool"')) {
        send({ choices: [{ index: 0, delta: { tool_calls: [{ index: 0, id: 'call_1', type: 'function', function: { name: 'run_query', arguments: JSON.stringify({ sql: 'UPDATE orders SET status = status WHERE id = 1' }) } }] } }] })
        send({ choices: [{ index: 0, delta: {}, finish_reason: 'tool_calls' }] })
        res.end('data: [DONE]\n\n')
        return
      }
      if (body.includes('@@hang@@')) { res.write(': hold\n\n'); await new Promise<void>((r) => req.on('close', r)); return }
      for (const piece of ['Here is a query.\n```sql\nSELECT ', 'id, customer ', 'FROM orders LIMIT 5;', '\n```\nIt has not been run.']) {
        send({ choices: [{ index: 0, delta: { content: piece } }] })
        await sleep(120)
      }
      send({ choices: [{ index: 0, delta: {}, finish_reason: 'stop' }] })
      send({ choices: [], usage: { prompt_tokens: 11, completion_tokens: 4 } })
      res.end('data: [DONE]\n\n')
    })()
  })
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', r))
  const port = (server.address() as AddressInfo).port
  return { url: `http://127.0.0.1:${port}/v1`, requests, close: () => new Promise((r) => { server.closeAllConnections(); server.close(() => r()) }) }
}
