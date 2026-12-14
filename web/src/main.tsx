import React from 'react'
import ReactDOM from 'react-dom/client'
import App from './App'
import './index.css'
import { RecoveryPage } from '@/pages/RecoveryPage'
import { recoveryApi } from '@/lib/recoveryApi'

// 在渲染前读取 localStorage 主题设置，避免闪烁
const savedTheme = localStorage.getItem('medmemo-settings')
if (savedTheme) {
  try {
    const parsed = JSON.parse(savedTheme)
    const theme = parsed?.state?.theme || 'system'
    if (theme === 'dark') {
      document.documentElement.classList.add('dark')
    } else if (theme === 'light') {
      document.documentElement.classList.remove('dark')
    } else {
      const prefersDark = window.matchMedia('(prefers-color-scheme: dark)').matches
      document.documentElement.classList.toggle('dark', prefersDark)
    }
  } catch {
    // ignore parse error
  }
}

// 离线恢复模式只绑定恢复接口，正常界面依赖的后端都不存在
const recovery = recoveryApi()

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    {recovery ? <RecoveryPage api={recovery} /> : <App />}
  </React.StrictMode>,
)
