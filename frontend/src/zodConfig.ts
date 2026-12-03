import { z } from 'zod'

// zod probes for Function() to compile faster parsers. The page's Content-Security-Policy forbids eval, so the probe
// is reported as a violation on every start; tell zod up front to use its plain parsers.
z.config({ jitless: true })
