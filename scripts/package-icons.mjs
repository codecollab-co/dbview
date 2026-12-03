// Renders build/appicon.svg to build/appicon.png (1024 px, transparent corners) with the Chromium that Playwright
// already installs for the frontend tests. `wails3 generate icons` then makes darwin/icons.icns and windows/icon.ico
// (see `make package-icons`).
import { createRequire } from 'node:module'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('..', import.meta.url))
const { chromium } = createRequire(`${root}frontend/`)('@playwright/test')
const svg = readFileSync(`${root}build/appicon.svg`, 'utf8')
const browser = await chromium.launch()
const page = await browser.newPage({ viewport: { width: 1024, height: 1024 } })
await page.setContent(`<style>html,body{margin:0;background:transparent}svg{display:block}</style>${svg}`)
await page.screenshot({ path: `${root}build/appicon.png`, omitBackground: true })
await browser.close()
console.log('wrote build/appicon.png')
