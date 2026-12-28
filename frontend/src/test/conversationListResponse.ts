export function conversationListResponse(conversations: readonly unknown[]) {
  return Response.json({ conversations, next_cursor: null })
}
