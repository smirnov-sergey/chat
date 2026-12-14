package dto

import (
	"time"

	"chat/internal/model/notification"
)

type NotificationCursorResponse struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
}

type NotificationPageResponse struct {
	Notifications []NotificationResponse      `json:"notifications"`
	NextCursor    *NotificationCursorResponse `json:"next_cursor"`
}

func ToNotificationPageResponse(page *notification.Page) NotificationPageResponse {
	response := NotificationPageResponse{Notifications: make([]NotificationResponse, len(page.Notifications))}
	for i, item := range page.Notifications {
		response.Notifications[i] = ToNotificationResponse(item)
	}

	if page.NextCursor != nil {
		response.NextCursor = &NotificationCursorResponse{
			ID:        page.NextCursor.ID,
			CreatedAt: page.NextCursor.CreatedAt.UTC(),
		}
	}

	return response
}

type NotificationResponse struct {
	ID                    int64      `json:"id"`
	ConversationID        int64      `json:"conversation_id"`
	ConversationMessageID *int64     `json:"conversation_message_id"`
	Kind                  string     `json:"kind"`
	ReadAt                *time.Time `json:"read_at"`
	CreatedAt             time.Time  `json:"created_at"`
}

func ToNotificationResponse(item notification.Notification) NotificationResponse {
	var readAt *time.Time
	if item.ReadAt != nil {
		value := item.ReadAt.UTC()
		readAt = &value
	}

	return NotificationResponse{
		ID:                    item.ID,
		ConversationID:        item.ConversationID,
		ConversationMessageID: item.ConversationMessageID,
		Kind:                  item.Kind,
		ReadAt:                readAt,
		CreatedAt:             item.CreatedAt.UTC(),
	}
}
