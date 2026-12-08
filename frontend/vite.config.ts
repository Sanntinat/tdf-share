import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// In development, /api goes to the Go backend (make -C backend run).
export default defineConfig({
  plugins: [react()],
  server: {
    proxy: {
      '/api': 'http://localhost:8081',
      '/healthz': 'http://localhost:8081',
    },
  },
})
