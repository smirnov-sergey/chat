package notification

import "time"

const (
	KindGroupInvitation        = "group_invitation"
	KindGroupTransferOwnership = "group_transfer_ownership"
	KindUserMention            = "user_mention"
)

type Notification struct {
	ID                    int64
	ConversationID        int64
	ConversationMessageID *int64
	Kind                  string
	ReadAt                *time.Time
	CreatedAt             time.Time
}

type Cursor struct {
	CreatedAt time.Time
	ID        int64
}

type Page struct {
	Notifications []Notification
	NextCursor    *Cursor
}
