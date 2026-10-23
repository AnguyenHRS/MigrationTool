import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// dist is emptied by scripts/clean-dist.mjs (it keeps dist/.gitkeep, which go:embed needs).
export default defineConfig({
  plugins: [react()],
  build: { outDir: 'dist', emptyOutDir: false },
})
