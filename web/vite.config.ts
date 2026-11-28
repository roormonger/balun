import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// The Go server embeds ../internal/web/dist, so the production build goes there.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: { outDir: '../internal/web/dist', emptyOutDir: true },
  server: {
    // `npm run dev` runs Vite with hot reload and forwards API calls to the Go server.
    proxy: { '/api': 'http://127.0.0.1:8090' },
  },
})
