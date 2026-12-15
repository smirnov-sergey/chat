import { env } from 'node:process'
import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vitest/config'

export default defineConfig({
  plugins: [vue()],
  server: {
    proxy: {
      '^/api/': {
        target: `http://127.0.0.1:${env.CHAT_DEV_HTTP_PORT || '8080'}`,
        rewrite: (path) => path.replace(/^\/api\//, '/'),
      },
    },
  },
  test: {
    environment: 'jsdom',
  },
})
