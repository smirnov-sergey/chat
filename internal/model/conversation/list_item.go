package conversation

import "time"

// ListItem contains the data needed to display a conversation in a user's list.
type ListItem struct {
	ID                    int64
	Type                  Type
	Title                 string
	CreatedAt             time.Time
	LastMessage           *Message
	HasUnread             bool
	FirstUnreadMessageID  *int64
	PeerLastReadMessageID *int64
	GroupMaxReadMessageID *int64
}

type ListCursor struct {
	ActivityAt time.Time
	ID         int64
}

type ListPage struct {
	Conversations []ListItem
	NextCursor    *ListCursor
}

// Cursor returns the current position of the item in the conversation list.
func (item ListItem) Cursor() ListCursor {
	activityAt := item.CreatedAt

	if item.LastMessage != nil {
		activityAt = item.LastMessage.CreatedAt
	}

	return ListCursor{ActivityAt: activityAt, ID: item.ID}
}
