package conversation_test

import (
	"testing"
	"time"

	"chat/internal/model/conversation"
)

func TestListItemCursor(t *testing.T) {
	createdAt := time.Date(2026, 12, 15, 10, 0, 0, 123456000, time.UTC)
	messageAt := createdAt.Add(time.Hour)
	editedAt := messageAt.Add(time.Hour)

	for _, tt := range []struct {
		name        string
		lastMessage *conversation.Message
		wantTime    time.Time
	}{
		{
			name:     "empty conversation",
			wantTime: createdAt,
		},
		{
			name:        "last visible message",
			lastMessage: &conversation.Message{ID: 50, Kind: conversation.MessageKindSent, CreatedAt: messageAt},
			wantTime:    messageAt,
		},
		{
			name:        "edited message",
			lastMessage: &conversation.Message{ID: 50, Kind: conversation.MessageKindSent, CreatedAt: messageAt, EditedAt: &editedAt},
			wantTime:    messageAt,
		},
		{
			name:        "system message",
			lastMessage: &conversation.Message{ID: 50, Kind: conversation.MessageKindJoinedByInvitation, CreatedAt: messageAt},
			wantTime:    messageAt,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			item := conversation.ListItem{ID: 7, CreatedAt: createdAt, LastMessage: tt.lastMessage}
			got := item.Cursor()
			want := conversation.ListCursor{ActivityAt: tt.wantTime, ID: item.ID}
			if got != want {
				t.Fatalf("cursor = %+v, want %+v", got, want)
			}
		})
	}
}
