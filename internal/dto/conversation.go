package dto

import (
	"time"

	"chat/internal/model/conversation"
)

type ConversationDirectRequest struct {
	RecipientUsername string `json:"recipient_username"`
}

type ConversationGroupRequest struct {
	Name      string   `json:"name"`
	Usernames []string `json:"usernames"`
}

type ConversationGroupRenameRequest struct {
	Name *string `json:"name"`
}

type ConversationGroupOwnershipTransferRequest struct {
	UserID int64 `json:"user_id"`
}

type ConversationGroupInvitationCreateRequest struct {
	Usernames []string `json:"usernames"`
}

type ConversationGroupInviteResponse struct {
	Token string `json:"token"`
}

type ConversationJoinRequest struct {
	Token string `json:"token"`
}

type ConversationGroupInvitationUpdateRequest struct {
	Status conversation.InvitationStatus `json:"status"`
}

type ConversationGroupInvitationResponse struct {
	ConversationID int64     `json:"conversation_id"`
	GroupName      string    `json:"group_name"`
	CreatedAt      time.Time `json:"created_at"`
}

func ToConversationGroupInvitationResponse(invitation conversation.GroupInvitation) ConversationGroupInvitationResponse {
	return ConversationGroupInvitationResponse{
		ConversationID: invitation.ConversationID,
		GroupName:      invitation.GroupName,
		CreatedAt:      invitation.CreatedAt.UTC(),
	}
}

type ConversationGroupResponse struct {
	ConversationResponse
	OwnerUserID int64  `json:"owner_user_id"`
	Name        string `json:"name"`
}

type ConversationGroupMemberResponse struct {
	UserID   int64  `json:"user_id"`
	Username string `json:"username"`
}

func ToConversationGroupResponse(group *conversation.Group) ConversationGroupResponse {
	return ConversationGroupResponse{
		ConversationResponse: ToConversationResponse(&group.Conversation),
		OwnerUserID:          group.OwnerUserID,
		Name:                 group.Name,
	}
}

type ConversationResponse struct {
	ID        int64             `json:"id"`
	Type      conversation.Type `json:"type"`
	CreatedAt time.Time         `json:"created_at"`
}

type ConversationListItemResponse struct {
	ID                    int64                        `json:"id"`
	Type                  conversation.Type            `json:"type"`
	Title                 string                       `json:"title"`
	CreatedAt             time.Time                    `json:"created_at"`
	LastMessage           *ConversationMessageResponse `json:"last_message"`
	HasUnread             bool                         `json:"has_unread"`
	FirstUnreadMessageID  *int64                       `json:"first_unread_message_id,omitempty"`
	PeerLastReadMessageID *int64                       `json:"peer_last_read_message_id,omitempty"`
	GroupMaxReadMessageID *int64                       `json:"group_max_read_message_id,omitempty"`
}

type ConversationListCursorResponse struct {
	ID         int64     `json:"id"`
	ActivityAt time.Time `json:"activity_at"`
}

type ConversationListPageResponse struct {
	Conversations []ConversationListItemResponse  `json:"conversations"`
	NextCursor    *ConversationListCursorResponse `json:"next_cursor"`
}

func ToConversationListPageResponse(page *conversation.ListPage) ConversationListPageResponse {
	response := ConversationListPageResponse{Conversations: make([]ConversationListItemResponse, len(page.Conversations))}
	for i, item := range page.Conversations {
		response.Conversations[i] = ToConversationListItemResponse(item)
	}

	if page.NextCursor != nil {
		response.NextCursor = &ConversationListCursorResponse{ID: page.NextCursor.ID, ActivityAt: page.NextCursor.ActivityAt.UTC()}
	}

	return response
}

func ToConversationListItemResponse(item conversation.ListItem) ConversationListItemResponse {
	response := ConversationListItemResponse{
		ID:                    item.ID,
		Type:                  item.Type,
		Title:                 item.Title,
		CreatedAt:             item.CreatedAt.UTC(),
		HasUnread:             item.HasUnread,
		FirstUnreadMessageID:  item.FirstUnreadMessageID,
		PeerLastReadMessageID: item.PeerLastReadMessageID,
		GroupMaxReadMessageID: item.GroupMaxReadMessageID,
	}

	if item.LastMessage != nil {
		lastMessage := ToConversationMessageResponse(item.LastMessage)
		response.LastMessage = &lastMessage
	}

	return response
}

func ToConversationResponse(c *conversation.Conversation) ConversationResponse {
	return ConversationResponse{
		ID:        c.ID,
		Type:      c.Type,
		CreatedAt: c.CreatedAt.UTC(),
	}
}
