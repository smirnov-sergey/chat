package handlers

import (
	"context"
	"net/http"

	"chat/internal/dto"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
)

const maxConversationDirectBodyBytes = 4 << 10
const maxConversationGroupBodyBytes = 16 << 10
const maxConversationMembersBodyBytes = 16 << 10
const maxConversationJoinBodyBytes = 4 << 10

type ConversationService interface {
	AddMembers(ctx context.Context, conversationID, currentUserID int64, usernames []string) error
	RemoveMember(ctx context.Context, conversationID, currentUserID, memberUserID int64) error
	ListByUser(ctx context.Context, currentUserID int64) ([]conversation.ListItem, error)
	GetByID(ctx context.Context, conversationID, currentUserID int64) (*conversation.Conversation, error)
	CreateDirect(ctx context.Context, currentUserID int64, recipientUsername string) (*conversation.Conversation, error)
	CreatePersonal(ctx context.Context, currentUserID int64) (*conversation.Conversation, error)
	CreateGroup(ctx context.Context, currentUserID int64, name string, usernames []string) (*conversation.Group, error)
	CreateGroupInvite(ctx context.Context, conversationID, currentUserID int64) (string, error)
	RevokeGroupInvite(ctx context.Context, conversationID, currentUserID int64) error
	JoinByInvite(ctx context.Context, currentUserID int64, token string) (*conversation.Group, error)
	ListPendingGroupInvitations(ctx context.Context, currentUserID int64) ([]conversation.GroupInvitation, error)
	RespondToInvitation(ctx context.Context, conversationID, currentUserID int64, response conversation.InvitationStatus) error
}

type ConversationHandler struct {
	conversationService ConversationService
}

func NewConversationHandler(conversationService ConversationService) *ConversationHandler {
	return &ConversationHandler{conversationService: conversationService}
}

func (h *ConversationHandler) ListByUser(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	currentUserID, ok := userIDFromContext(r.Context())
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	conversations, err := h.conversationService.ListByUser(r.Context(), currentUserID)
	if err != nil {
		handleError(w, err)
		return
	}

	response := make([]dto.ConversationListItemResponse, len(conversations))
	for i := range conversations {
		response[i] = dto.ToConversationListItemResponse(conversations[i])
	}

	writeJSON(w, http.StatusOK, response)
}

func (h *ConversationHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	currentUserID, ok := userIDFromContext(r.Context())
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	conversationID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		handleError(w, errInvalidConversationID)
		return
	}

	c, err := h.conversationService.GetByID(r.Context(), conversationID, currentUserID)
	if err != nil {
		handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, dto.ToConversationResponse(c))
}

func (h *ConversationHandler) CreateDirect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	currentUserID, ok := userIDFromContext(r.Context())
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	var request *dto.ConversationDirectRequest
	if err := decodeJSONRequest(w, r, maxConversationDirectBodyBytes, &request); err != nil {
		handleError(w, err)
		return
	}

	if request == nil {
		handleError(w, errInvalidRequestBody)
		return
	}

	c, err := h.conversationService.CreateDirect(r.Context(), currentUserID, request.RecipientUsername)
	if err != nil {
		handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, dto.ToConversationResponse(c))
}

func (h *ConversationHandler) CreatePersonal(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	currentUserID, ok := userIDFromContext(r.Context())
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	c, err := h.conversationService.CreatePersonal(r.Context(), currentUserID)
	if err != nil {
		handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, dto.ToConversationResponse(c))
}

func (h *ConversationHandler) CreateGroup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	currentUserID, ok := userIDFromContext(r.Context())
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	var request *dto.ConversationGroupRequest
	if err := decodeJSONRequest(w, r, maxConversationGroupBodyBytes, &request); err != nil {
		handleError(w, err)
		return
	}

	if request == nil {
		handleError(w, errInvalidRequestBody)
		return
	}

	group, err := h.conversationService.CreateGroup(r.Context(), currentUserID, request.Name, request.Usernames)
	if err != nil {
		handleError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, dto.ToConversationGroupResponse(group))
}

func (h *ConversationHandler) AddMembers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	currentUserID, ok := userIDFromContext(r.Context())
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	conversationID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		handleError(w, errInvalidConversationID)
		return
	}

	var request *dto.ConversationMembersRequest
	if err := decodeJSONRequest(w, r, maxConversationMembersBodyBytes, &request); err != nil {
		handleError(w, err)
		return
	}

	if request == nil {
		handleError(w, errInvalidRequestBody)
		return
	}

	if err := h.conversationService.AddMembers(r.Context(), conversationID, currentUserID, request.Usernames); err != nil {
		handleError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *ConversationHandler) RemoveMember(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	currentUserID, ok := userIDFromContext(r.Context())
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	conversationID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		handleError(w, errInvalidConversationID)
		return
	}

	memberUserID, ok := parsePositiveID(r.PathValue("user_id"))
	if !ok {
		handleError(w, errInvalidUserID)
		return
	}

	if err := h.conversationService.RemoveMember(r.Context(), conversationID, currentUserID, memberUserID); err != nil {
		handleError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *ConversationHandler) CreateGroupInvite(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	currentUserID, ok := userIDFromContext(r.Context())
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	conversationID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		handleError(w, errInvalidConversationID)
		return
	}

	token, err := h.conversationService.CreateGroupInvite(r.Context(), conversationID, currentUserID)
	if err != nil {
		handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, dto.ConversationGroupInviteResponse{Token: token})
}

func (h *ConversationHandler) RevokeGroupInvite(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	currentUserID, ok := userIDFromContext(r.Context())
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	conversationID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		handleError(w, errInvalidConversationID)
		return
	}

	if err := h.conversationService.RevokeGroupInvite(r.Context(), conversationID, currentUserID); err != nil {
		handleError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *ConversationHandler) JoinByInvite(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	currentUserID, ok := userIDFromContext(r.Context())
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	var request *dto.ConversationJoinRequest
	if err := decodeJSONRequest(w, r, maxConversationJoinBodyBytes, &request); err != nil {
		handleError(w, err)
		return
	}

	if request == nil || request.Token == "" {
		handleError(w, errInvalidRequestBody)
		return
	}

	group, err := h.conversationService.JoinByInvite(r.Context(), currentUserID, request.Token)
	if err != nil {
		handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, dto.ToConversationGroupResponse(group))
}
