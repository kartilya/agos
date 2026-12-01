import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import App from './App.tsx'
import { watchInstall } from './lib/install'
import { initMode } from './lib/mode'
import './styles/tokens.css'
import './styles/base.css'
import './styles/speeds.css'
import './styles/columns.css'
import './styles/torrents.css'
import './styles/detail.css'
import './styles/about.css'
import './styles/home.css'
import './styles/add.css'
import './styles/activity.css'
import './styles/settings.css'
import './styles/saved.css'
import './styles/shows.css'
import './styles/feedbrowse.css'
import './styles/rowmenu.css'

initMode()
watchInstall()

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
