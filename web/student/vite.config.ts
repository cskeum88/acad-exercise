import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

const target = 'http://localhost:8080'

export default defineConfig({
  base: '/',
  plugins: [react()],
  build: { outDir: 'dist/app', emptyOutDir: true },
  server: {
    proxy: {
      '/api': target,
      '/auth': target,
      '/demo': target,
      '/payments': target,
    },
  },
})
