type LoginResult =
  | { status: 'signed-in'; username: string }
  | { status: 'invalid-credentials' | 'rate-limited' }

export async function login(username: string, password: string): Promise<LoginResult> {
  const response = await fetch('/api/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username, password }),
  })

  if (response.status === 401) {
    return { status: 'invalid-credentials' }
  }
  if (response.status === 429) {
    return { status: 'rate-limited' }
  }
  if (!response.ok) {
    throw new Error(`Login request failed with HTTP ${response.status}`)
  }

  const body: unknown = await response.json()
  if (
    typeof body !== 'object' ||
    body === null ||
    !('username' in body) ||
    typeof body.username !== 'string'
  ) {
    throw new Error('Unexpected login response')
  }

  return { status: 'signed-in', username: body.username }
}
