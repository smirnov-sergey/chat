package notification

import "time"

type Notification struct {
	ID             int64
	ConversationID int64
	Kind           string
	ReadAt         *time.Time
	CreatedAt      time.Time
}
