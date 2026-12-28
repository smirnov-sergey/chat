import { apiClient } from '../../shared/api/client'
import type { components } from '../../shared/api/schema'

export type CurrentUser = Pick<components['schemas']['UserResponse'], 'id' | 'username' | 'name' | 'created_at'>
type SignedIn = { status: 'signed-in'; user: CurrentUser }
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

  return { status: 'signed-in', user: readUser(data) }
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

  return { status: 'signed-in', user: readUser(data) }
}

export async function getCurrentUser(signal?: AbortSignal): Promise<CurrentUser | null> {
  const { data, response } = await apiClient.GET('/users/me', { signal })
  if (response.status === 401) {
    return null
  }
  if (!response.ok) {
    throw new Error(`Current user request failed with HTTP ${response.status}`)
  }

  return readUser(data)
}

export async function logout(): Promise<void> {
  const { response } = await apiClient.POST('/auth/logout')
  if (response.status !== 204) {
    throw new Error(`Logout request failed with HTTP ${response.status}`)
  }
}

function readUser(profile: components['schemas']['UserResponse'] | undefined): CurrentUser {
  if (
    typeof profile?.username !== 'string' || !Number.isInteger(profile.id) || profile.id <= 0 ||
    typeof profile.name !== 'string' || typeof profile.created_at !== 'string' ||
    Number.isNaN(Date.parse(profile.created_at))
  ) {
    throw new Error('Unexpected user profile response')
  }

  const { id, username, name, created_at } = profile
  return { id, username, name, created_at }
}
