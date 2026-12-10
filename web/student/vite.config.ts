import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

const target = 'http://localhost:8080'

export default defineConfig({
  base: '/',
  plugins: [react()],
  // 공용 모듈(web/shared)이 학생 화면의 react 를 쓰도록 한다.
  resolve: { dedupe: ['react', 'react-dom'] },
  build: { outDir: 'dist/app', emptyOutDir: true },
  server: {
    fs: { allow: ['..'] },
    proxy: {
      '/api': target,
      '/auth': target,
      '/demo': target,
      '/payments': target,
    },
  },
})
