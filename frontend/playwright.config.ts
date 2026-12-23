import { env } from 'node:process'
import { defineConfig } from '@playwright/test'

const runningServer = env.CHAT_E2E_BASE_URL
const vitePort = Number(env.CHAT_E2E_VITE_PORT || 15173)
const baseURL = runningServer || `http://127.0.0.1:${vitePort}`

export default defineConfig({
  testDir: './e2e',
  testMatch: '**/*.e2e.ts',
  use: {
    baseURL,
    trace: 'retain-on-failure',
  },
  webServer: runningServer
    ? undefined
    : {
        command: `npm run dev -- --host 127.0.0.1 --port ${vitePort} --strictPort`,
        url: `${baseURL}/api/health`,
        env: { CHAT_DEV_HTTP_PORT: env.CHAT_DEV_HTTP_PORT || '18080' },
        reuseExistingServer: false,
      },
})
