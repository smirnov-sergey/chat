package dto

import (
	"time"

	"chat/internal/model/conversation"
)

type ConversationMessageRequest struct {
	Text            string `json:"text"`
	ClientMessageID string `json:"client_message_id"`
}

type ConversationMessageEditRequest struct {
	Text *string `json:"text"`
}

type ConversationReadMarkerRequest struct {
	MessageID int64 `json:"message_id"`
}

type ConversationMessagePageResponse struct {
	Messages   []ConversationMessageResponse `json:"messages"`
	NextCursor *int64                        `json:"next_cursor"`
}

func ToConversationMessagePageResponse(page *conversation.MessagePage) ConversationMessagePageResponse {
	messages := make([]ConversationMessageResponse, len(page.Messages))
	for i := range page.Messages {
		messages[i] = ToConversationMessageResponse(&page.Messages[i])
	}
	return ConversationMessagePageResponse{Messages: messages, NextCursor: page.NextCursor}
}

type ConversationMessageResponse struct {
	ID              int64                    `json:"id"`
	ConversationID  int64                    `json:"conversation_id"`
	SenderUserID    int64                    `json:"sender_user_id"`
	SenderUsername  string                   `json:"sender_username,omitempty"`
	ClientMessageID string                   `json:"client_message_id,omitempty"`
	Kind            conversation.MessageKind `json:"kind"`
	Text            string                   `json:"text"`
	CreatedAt       time.Time                `json:"created_at"`
	EditedAt        *time.Time               `json:"edited_at,omitempty"`
}

func ToConversationMessageResponse(message *conversation.Message) ConversationMessageResponse {
	response := ConversationMessageResponse{
		ID:             message.ID,
		ConversationID: message.ConversationID,
		SenderUserID:   message.SenderUserID,
		SenderUsername: message.SenderUsername,
		Kind:           message.Kind,
		Text:           message.Text,
		CreatedAt:      message.CreatedAt.UTC(),
	}

	if message.ClientMessageID != nil {
		response.ClientMessageID = *message.ClientMessageID
	}

	if message.EditedAt != nil {
		editedAt := message.EditedAt.UTC()
		response.EditedAt = &editedAt
	}

	return response
}
