package notification

import "time"

const (
	KindGroupInvitation        = "group_invitation"
	KindGroupTransferOwnership = "group_transfer_ownership"
)

type Notification struct {
	ID             int64
	ConversationID int64
	Kind           string
	ReadAt         *time.Time
	CreatedAt      time.Time
}
