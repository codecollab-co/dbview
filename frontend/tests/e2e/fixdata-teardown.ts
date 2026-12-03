import { teardown } from './fixdata-seed'

/** The restart test in data-transfer starts an adapter detached, so Playwright does not own it: stop whatever answers on our port, or the next run reuses its old bundle. */
async function stopAdapter(): Promise<void> {
  try {
    const h = (await (await fetch('http://127.0.0.1:55463/health')).json()) as { pid?: number }
    if (typeof h.pid === 'number') process.kill(h.pid, 'SIGTERM')
  } catch { /* nothing is listening */ }
}

export default async function globalTeardown(): Promise<void> {
  teardown()
  await stopAdapter()
}
