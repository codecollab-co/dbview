import { describe, expect, it } from 'vitest'
import { SystemHeartbeat } from '../src/bindings/events'

// The generated bindings are the only link to Go. If the Go event name changes
// without regenerating (make bindings), the UI would silently stop updating.
describe('generated bindings', () => {
  it('keeps the heartbeat event name the Go side emits', () => {
    expect(SystemHeartbeat).toBe('system.heartbeat')
  })
})
