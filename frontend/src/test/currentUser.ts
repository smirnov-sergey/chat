import type { CurrentUser } from '../modules/auth/api'

export const currentUser = {
  id: 1,
  username: 'alice',
  name: 'Алиса',
  created_at: '2026-12-15T10:00:00Z',
} satisfies CurrentUser
