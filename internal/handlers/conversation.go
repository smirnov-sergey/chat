package handlers

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"chat/internal/dto"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
)

const maxConversationDirectBodyBytes = 4 << 10
const maxConversationGroupBodyBytes = 16 << 10
const maxGroupUpdateBodyBytes = 4 << 10
const maxConversationJoinBodyBytes = 4 << 10

type ConversationService interface {
	CreateInvitations(ctx context.Context, conversationID, currentUserID int64, usernames []string) error
	RemoveMember(ctx context.Context, conversationID, currentUserID, memberUserID int64) error
	ListPageByUser(ctx context.Context, currentUserID int64, before *conversation.ListCursor) (*conversation.ListPage, error)
	GetByID(ctx context.Context, conversationID, currentUserID int64) (*conversation.Conversation, error)
	GetGroupByID(ctx context.Context, conversationID, currentUserID int64) (*conversation.Group, error)
	ListGroupMembers(ctx context.Context, conversationID, currentUserID int64) ([]conversation.GroupMember, error)
	CreateDirect(ctx context.Context, currentUserID int64, recipientUsername string) (*conversation.Conversation, error)
	CreatePersonal(ctx context.Context, currentUserID int64) (*conversation.Conversation, error)
	CreateGroup(ctx context.Context, currentUserID int64, name string, usernames []string) (*conversation.Group, error)
	RenameGroup(ctx context.Context, conversationID, currentUserID int64, name string) (*conversation.Group, error)
	TransferGroupOwnership(ctx context.Context, conversationID, currentUserID, newOwnerUserID int64) (*conversation.Group, error)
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

	before, err := parseConversationListCursor(r.URL.RawQuery)
	if err != nil {
		handleError(w, err)
		return
	}
	page, err := h.conversationService.ListPageByUser(r.Context(), currentUserID, before)
	if err != nil {
		handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, dto.ToConversationListPageResponse(page))
}

func parseConversationListCursor(rawQuery string) (*conversation.ListCursor, error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, conversation.ErrInvalidListCursor
	}

	ids, hasID := query["before_id"]
	timestamps, hasTimestamp := query["before_activity_at"]
	if !hasID && !hasTimestamp {
		return nil, nil
	}

	if len(ids) != 1 || len(timestamps) != 1 {
		return nil, conversation.ErrInvalidListCursor
	}

	id, ok := parsePositiveID(ids[0])
	if !ok {
		return nil, conversation.ErrInvalidListCursor
	}

	activityAt, err := time.Parse(time.RFC3339Nano, timestamps[0])
	if err != nil || activityAt.IsZero() {
		return nil, conversation.ErrInvalidListCursor
	}

	return &conversation.ListCursor{ID: id, ActivityAt: activityAt.UTC()}, nil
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

func (h *ConversationHandler) GetGroupByID(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	ctx := r.Context()
	currentUserID, ok := userIDFromContext(ctx)
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	conversationID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		handleError(w, errInvalidConversationID)
		return
	}

	group, err := h.conversationService.GetGroupByID(ctx, conversationID, currentUserID)
	if err != nil {
		handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, dto.ToConversationGroupResponse(group))
}

func (h *ConversationHandler) ListGroupMembers(w http.ResponseWriter, r *http.Request) {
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

	members, err := h.conversationService.ListGroupMembers(r.Context(), conversationID, currentUserID)
	if err != nil {
		handleError(w, err)
		return
	}

	response := make([]dto.ConversationGroupMemberResponse, len(members))
	for i, member := range members {
		response[i] = dto.ConversationGroupMemberResponse{UserID: member.UserID, Username: member.Username}
	}

	writeJSON(w, http.StatusOK, response)
}

func (h *ConversationHandler) RenameGroup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	ctx := r.Context()
	currentUserID, ok := userIDFromContext(ctx)
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	conversationID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		handleError(w, errInvalidConversationID)
		return
	}

	var request dto.ConversationGroupRenameRequest
	if err := decodeJSONRequest(w, r, maxGroupUpdateBodyBytes, &request); err != nil {
		handleError(w, err)
		return
	}

	if request.Name == nil {
		handleError(w, errInvalidRequestBody)
		return
	}

	group, err := h.conversationService.RenameGroup(ctx, conversationID, currentUserID, *request.Name)
	if err != nil {
		handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, dto.ToConversationGroupResponse(group))
}

func (h *ConversationHandler) TransferGroupOwnership(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	ctx := r.Context()
	currentUserID, ok := userIDFromContext(ctx)
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	conversationID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		handleError(w, errInvalidConversationID)
		return
	}

	var request dto.ConversationGroupOwnershipTransferRequest
	if err := decodeJSONRequest(w, r, maxGroupUpdateBodyBytes, &request); err != nil {
		handleError(w, err)
		return
	}

	if request.UserID <= 0 {
		handleError(w, errInvalidRequestBody)
		return
	}

	group, err := h.conversationService.TransferGroupOwnership(ctx, conversationID, currentUserID, request.UserID)
	if err != nil {
		handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, dto.ToConversationGroupResponse(group))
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
