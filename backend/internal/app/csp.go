package app

// ContentSecurityPolicy is the policy of the app's web view. The page loads only bundled files: no remote scripts,
// no inline scripts and no eval. Inline styles are allowed because the editor (Monaco) writes style elements and
// React sets style attributes; blob: is for the editor's worker and for images made in the page.
//
// It is set twice, as a header by the desktop asset handler and as a <meta> tag by the production build
// (frontend/vite.config.ts); the two must be the same text, and tests/app/csp_test.go checks that they are.
// frame-ancestors is left out because a <meta> tag cannot carry it.
const ContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; " +
	"font-src 'self' data:; worker-src 'self' blob:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'"
