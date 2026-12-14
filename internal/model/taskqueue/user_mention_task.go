package taskqueue

type UserMentionTask struct {
	ID                    int64
	ConversationMessageID int64
	RecipientUserID       int64
	Attempts              int
}
