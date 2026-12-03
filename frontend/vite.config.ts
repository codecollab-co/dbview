import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'

// The production page carries the same Content-Security-Policy as the desktop asset handler sends as a header
// (backend/internal/app/csp.go; tests/app/csp_test.go keeps the two equal). Not in `vite dev`: the dev server
// injects an inline script for hot reload, which this policy forbids by design.
export const CSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; worker-src 'self' blob:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'"

export default defineConfig({
  plugins: [react(), {
    name: 'dbview-csp',
    apply: 'build',
    transformIndexHtml: (html) => html.replace('<meta charset="UTF-8" />', `<meta charset="UTF-8" />\n    <meta http-equiv="Content-Security-Policy" content="${CSP}" />`),
  }],
  resolve: {
    alias: {
      // monaco-editor's exports map covers only .js files, so its icon font stylesheet needs a direct path.
      '@monaco-codicons': fileURLToPath(new URL('./node_modules/monaco-editor/esm/vs/base/browser/ui/codicons/codicon/codicon.css', import.meta.url)),
    },
  },
  build: { chunkSizeWarningLimit: 4000 }, // the lazily loaded editor chunk is large by nature
  test: { include: ['tests/**/*.test.{ts,tsx}'], exclude: ['tests/e2e/**'], environment: 'node' },
})
