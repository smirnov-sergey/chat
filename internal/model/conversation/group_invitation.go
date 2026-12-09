package conversation

import "time"

type GroupInvitation struct {
	ConversationID int64
	GroupName      string
	CreatedAt      time.Time
}
