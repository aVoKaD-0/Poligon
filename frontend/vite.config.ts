import react from '@vitejs/plugin-react'
import { defineConfig, loadEnv } from 'vite'

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), 'PLATFORM_')
  const target = process.env.PLATFORM_PROXY_TARGET || env.PLATFORM_PROXY_TARGET || 'http://127.0.0.1:8080'
  const proxy = { '^/api/v1(?:/|$)': { target, changeOrigin: true } }
  return {
    plugins: [react()],
    server: { host: '127.0.0.1', port: 5173, strictPort: true, proxy },
    preview: { host: '127.0.0.1', port: 4173, strictPort: true, proxy },
  }
})
