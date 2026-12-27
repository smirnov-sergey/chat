package conversation

import "time"

type MessageKind string

type MessageDeletionScope string

const (
	MessageDeletionScopeSelf MessageDeletionScope = "self"
	MessageDeletionScopeAll  MessageDeletionScope = "all"
)

const (
	MessageKindSent               MessageKind = "sent"
	MessageKindJoinedByLink       MessageKind = "joined_by_link"
	MessageKindJoinedByInvitation MessageKind = "joined_by_invitation"
	MessageKindLeftGroup          MessageKind = "left_group"
	MessageKindRemovedFromGroup   MessageKind = "removed_from_group"
)

type Message struct {
	ID               int64
	ConversationID   int64
	SenderUserID     int64
	SenderUsername   string
	ClientMessageID  *string
	Kind             MessageKind
	Text             string
	CreatedAt        time.Time
	EditedAt         *time.Time
	OriginalTextHash []byte
	File             *MessageFile
}

type MessagePage struct {
	Messages   []Message
	NextCursor *int64
}

type MessageResult struct {
	Message *Message
	UserIDs []int64
}

type MessageDeletionResult struct {
	UserIDs    []int64
	StorageKey *string
}
