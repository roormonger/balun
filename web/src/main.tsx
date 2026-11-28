import { Toast } from '@heroui/react'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router'
import App from './App'
import './index.css'

// HeroUI themes follow the `dark` class on <html>; mirror the system setting.
const media = window.matchMedia('(prefers-color-scheme: dark)')
const applyTheme = () => {
  document.documentElement.classList.toggle('dark', media.matches)
  document.documentElement.dataset.theme = media.matches ? 'dark' : 'light'
}
applyTheme()
media.addEventListener('change', applyTheme)

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <BrowserRouter>
      <Toast.Provider />
      <App />
    </BrowserRouter>
  </StrictMode>,
)
