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

  return { status: 'signed-in', username: await readUsername(response) }
}

export async function getCurrentUsername(): Promise<string | null> {
  const response = await fetch('/api/users/me')
  if (response.status === 401) {
    return null
  }
  if (!response.ok) {
    throw new Error(`Current user request failed with HTTP ${response.status}`)
  }

  return readUsername(response)
}

async function readUsername(response: Response): Promise<string> {
  const body: unknown = await response.json()
  if (
    typeof body !== 'object' ||
    body === null ||
    !('username' in body) ||
    typeof body.username !== 'string'
  ) {
    throw new Error('Unexpected user profile response')
  }

  return body.username
}
