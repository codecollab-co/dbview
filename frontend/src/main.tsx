import './zodConfig' // first: it must run before any schema is built
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { selectApi } from './api'
import { App } from './app/App'
import { registerCompare } from './features/compare/register'
import { registerEr } from './features/er/register'
import './styles/tokens.css'
import './styles/base.css'
import './styles/shell.css'
import './styles/ai.css'
import './styles/data.css'
import './styles/nav.css'

registerEr()
registerCompare()

const rootElement = document.getElementById('root')
if (!rootElement) throw new Error('index.html has no #root element')
const root = createRoot(rootElement)

if (import.meta.env.MODE !== 'production' && new URLSearchParams(location.search).get('spike') === 'grid') {
  void import('./spikes/SpikeGrid').then(({ SpikeGrid }) => root.render(<StrictMode><SpikeGrid /></StrictMode>))
} else {
  void selectApi().then((api) => root.render(<StrictMode><App api={api} /></StrictMode>))
}
