import { defineConfig } from '@playwright/test'

const baseURL = 'http://127.0.0.1:15173'

export default defineConfig({
  testDir: './e2e',
  testMatch: '**/*.e2e.ts',
  use: {
    baseURL,
    trace: 'retain-on-failure',
  },
  webServer: {
    command: 'npm run dev -- --host 127.0.0.1 --port 15173 --strictPort',
    url: `${baseURL}/api/health`,
    env: { CHAT_DEV_HTTP_PORT: '18080' },
    reuseExistingServer: false,
  },
})
