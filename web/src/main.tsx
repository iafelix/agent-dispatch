import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import '../themes/norse/theme.css'
import './styles.css'
import App from './App'

createRoot(document.getElementById('root') as HTMLElement).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
