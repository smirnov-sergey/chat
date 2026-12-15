import { apiClient } from './client'
import type { components } from './schema'

type SignedIn = { status: 'signed-in'; username: string }
type LoginResult = SignedIn | { status: 'invalid-credentials' | 'rate-limited' }
type RegistrationResult =
  | SignedIn
  | { status: 'invalid-registration' | 'username-taken' | 'rate-limited' }

export async function register(
  body: components['schemas']['UserRegistrationRequest'],
): Promise<RegistrationResult> {
  const { data, response } = await apiClient.POST('/auth/register', { body })

  if (response.status === 400) {
    return { status: 'invalid-registration' }
  }
  if (response.status === 409) {
    return { status: 'username-taken' }
  }
  if (response.status === 429) {
    return { status: 'rate-limited' }
  }
  if (!response.ok) {
    throw new Error(`Registration request failed with HTTP ${response.status}`)
  }

  return { status: 'signed-in', username: readUsername(data) }
}

export async function login(username: string, password: string): Promise<LoginResult> {
  const { data, response } = await apiClient.POST('/auth/login', {
    body: { username, password },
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

  return { status: 'signed-in', username: readUsername(data) }
}

export async function getCurrentUsername(signal?: AbortSignal): Promise<string | null> {
  const { data, response } = await apiClient.GET('/users/me', { signal })
  if (response.status === 401) {
    return null
  }
  if (!response.ok) {
    throw new Error(`Current user request failed with HTTP ${response.status}`)
  }

  return readUsername(data)
}

export async function logout(): Promise<void> {
  const { response } = await apiClient.POST('/auth/logout')
  if (response.status !== 204) {
    throw new Error(`Logout request failed with HTTP ${response.status}`)
  }
}

function readUsername(profile: components['schemas']['UserResponse'] | undefined): string {
  if (typeof profile?.username !== 'string') {
    throw new Error('Unexpected user profile response')
  }

  return profile.username
}
