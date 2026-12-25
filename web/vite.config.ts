import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    // The API of the local environment. NGINX picks the site by the Host header.
    proxy: {
      '/api': {
        target: `http://127.0.0.1:${process.env.NGINX_PORT ?? 8080}`,
        headers: { host: 'app.localhost' },
      },
    },
  },
  test: {
    // Not the end-to-end tests in e2e/, which Playwright runs.
    include: ['src/**/*.test.{ts,tsx}'],
    environment: 'jsdom',
    setupFiles: 'src/test/test-setup.ts',
    // Lets Testing Library clean up after each test.
    globals: true,
    unstubGlobals: true,
  },
})
