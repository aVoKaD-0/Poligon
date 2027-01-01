import { Workspace } from './v22/Workspace'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { App } from './App'
import './index.css'

createRoot(document.getElementById('root')!).render(
  <StrictMode>{import.meta.env.VITE_PLATFORM_22 === 'true' ? <Workspace /> : <App />}</StrictMode>,
)
