export function parseInviteeUsernames(value: string): string[] {
  return value.split(/[,\n]/).map((username) => username.trim()).filter(Boolean)
}
