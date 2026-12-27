package handlers

import (
	"context"
	"mime"
	"net/http"
	"net/url"
	"strconv"

	"chat/internal/dto"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
	"chat/internal/service"
	"chat/internal/validation"
)

const maxConversationMessageBodyBytes = 64 << 10
const maxConversationReadMarkerBodyBytes = 4 << 10

type ConversationMessageService interface {
	Create(ctx context.Context, conversationID, currentUserID int64, text string, clientMessageID string, upload *conversation.MessageFileUpload) (*conversation.Message, error)
	GetFile(ctx context.Context, conversationID, currentUserID, messageID, fileID int64) (*service.MessageFileDownload, error)
	Edit(ctx context.Context, conversationID, currentUserID, messageID int64, text string) (*conversation.Message, error)
	List(ctx context.Context, conversationID, currentUserID int64, beforeID *int64) (*conversation.MessagePage, error)
	ListAfter(ctx context.Context, conversationID, currentUserID, afterID int64) (*conversation.MessagePage, error)
	Search(ctx context.Context, conversationID, currentUserID int64, query string, beforeID *int64) (*conversation.MessagePage, error)
	ListGroupMessageReaders(ctx context.Context, conversationID, currentUserID, messageID int64) ([]conversation.GroupMember, error)
	AdvanceReadMarker(ctx context.Context, conversationID, currentUserID, messageID int64) error
	Delete(ctx context.Context, conversationID, currentUserID, messageID int64, scope conversation.MessageDeletionScope) error
}

type ConversationMessageHandler struct {
	conversationMessageService ConversationMessageService
	maxFileSize                int64
}

func NewConversationMessageHandler(conversationMessageService ConversationMessageService, maxFileSize int64) *ConversationMessageHandler {
	return &ConversationMessageHandler{conversationMessageService: conversationMessageService, maxFileSize: maxFileSize}
}

func (h *ConversationMessageHandler) Create(w http.ResponseWriter, r *http.Request) {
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

	var request *dto.ConversationMessageRequest
	var upload *conversation.MessageFileUpload
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))

	switch mediaType {
	case "application/json":
		if err := decodeJSONRequest(w, r, maxConversationMessageBodyBytes, &request); err != nil {
			handleError(w, err)
			return
		}
		if request == nil {
			handleError(w, errInvalidRequestBody)
			return
		}
	case "multipart/form-data":
		if err := setMessageFileTransferDeadline(w, true); err != nil {
			handleError(w, err)
			return
		}
		err := parseMessageMultipartForm(w, r, h.maxFileSize)
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		if err != nil {
			handleError(w, err)
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			handleError(w, err)
			return
		}
		defer file.Close()
		_, params, _ := mime.ParseMediaType(header.Header.Get("Content-Disposition"))
		request = &dto.ConversationMessageRequest{
			Text: r.PostForm.Get("text"), ClientMessageID: r.PostForm.Get("client_message_id"),
		}
		upload = &conversation.MessageFileUpload{Filename: params["filename"], File: file}
	default:
		handleError(w, errUnsupportedMessageMediaType)
		return
	}

	message, err := h.conversationMessageService.Create(r.Context(), conversationID, currentUserID, request.Text, request.ClientMessageID, upload)
	if err != nil {
		handleError(w, err)
		return
	}

	if writer, ok := w.(*statusResponseWriter); ok {
		writer.conversationMessageID = message.ID
	}

	writeJSON(w, http.StatusCreated, dto.ToConversationMessageResponse(message))
}

func (h *ConversationMessageHandler) Edit(w http.ResponseWriter, r *http.Request) {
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

	messageID, ok := parsePositiveID(r.PathValue("message_id"))
	if !ok {
		handleError(w, errInvalidMessageID)
		return
	}

	var request *dto.ConversationMessageEditRequest
	if err := decodeJSONRequest(w, r, maxConversationMessageBodyBytes, &request); err != nil {
		handleError(w, err)
		return
	}

	if request == nil {
		handleError(w, errInvalidRequestBody)
		return
	}

	if request.Text == nil {
		handleError(w, validation.ErrInvalidConversationMessageText)
		return
	}

	message, err := h.conversationMessageService.Edit(ctx, conversationID, currentUserID, messageID, *request.Text)
	if err != nil {
		handleError(w, err)
		return
	}

	if writer, ok := w.(*statusResponseWriter); ok {
		writer.conversationMessageID = message.ID
	}

	writeJSON(w, http.StatusOK, dto.ToConversationMessageResponse(message))
}

func (h *ConversationMessageHandler) Delete(w http.ResponseWriter, r *http.Request) {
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

	messageID, ok := parsePositiveID(r.PathValue("message_id"))
	if !ok {
		handleError(w, errInvalidMessageID)
		return
	}

	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(params["scope"]) != 1 {
		handleError(w, conversation.ErrInvalidMessageDeletionScope)
		return
	}

	scope := conversation.MessageDeletionScope(params.Get("scope"))
	if scope != conversation.MessageDeletionScopeSelf && scope != conversation.MessageDeletionScopeAll {
		handleError(w, conversation.ErrInvalidMessageDeletionScope)
		return
	}

	if err := h.conversationMessageService.Delete(ctx, conversationID, currentUserID, messageID, scope); err != nil {
		handleError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *ConversationMessageHandler) AdvanceReadMarker(w http.ResponseWriter, r *http.Request) {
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

	var request dto.ConversationReadMarkerRequest
	if err := decodeJSONRequest(w, r, maxConversationReadMarkerBodyBytes, &request); err != nil {
		handleError(w, err)
		return
	}

	if request.MessageID <= 0 {
		handleError(w, errInvalidRequestBody)
		return
	}

	if err := h.conversationMessageService.AdvanceReadMarker(ctx, conversationID, currentUserID, request.MessageID); err != nil {
		handleError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *ConversationMessageHandler) ListGroupMessageReaders(w http.ResponseWriter, r *http.Request) {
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

	messageID, ok := parsePositiveID(r.PathValue("message_id"))
	if !ok {
		handleError(w, errInvalidMessageID)
		return
	}

	readers, err := h.conversationMessageService.ListGroupMessageReaders(ctx, conversationID, currentUserID, messageID)
	if err != nil {
		handleError(w, err)
		return
	}

	response := make([]dto.ConversationGroupMemberResponse, len(readers))
	for i, reader := range readers {
		response[i] = dto.ConversationGroupMemberResponse{UserID: reader.UserID, Username: reader.Username}
	}

	writeJSON(w, http.StatusOK, response)
}

func (h *ConversationMessageHandler) List(w http.ResponseWriter, r *http.Request) {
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

	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		handleError(w, conversation.ErrInvalidCursor)
		return
	}

	before, hasBefore := query["before_id"]
	after, hasAfter := query["after_id"]
	var page *conversation.MessagePage

	switch {
	case hasBefore && hasAfter:
		handleError(w, errConflictingMessageCursors)
		return
	case hasAfter:
		if len(after) != 1 {
			handleError(w, conversation.ErrInvalidAfterCursor)
			return
		}

		afterID, parseErr := strconv.ParseInt(after[0], 10, 64)
		if parseErr != nil || afterID < 0 {
			handleError(w, conversation.ErrInvalidAfterCursor)
			return
		}

		page, err = h.conversationMessageService.ListAfter(ctx, conversationID, currentUserID, afterID)
	case hasBefore:
		if len(before) != 1 {
			handleError(w, conversation.ErrInvalidCursor)
			return
		}

		beforeID, ok := parsePositiveID(before[0])
		if !ok {
			handleError(w, conversation.ErrInvalidCursor)
			return
		}

		page, err = h.conversationMessageService.List(ctx, conversationID, currentUserID, &beforeID)
	default:
		page, err = h.conversationMessageService.List(ctx, conversationID, currentUserID, nil)
	}

	if err != nil {
		handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, dto.ToConversationMessagePageResponse(page))
}

func (h *ConversationMessageHandler) Search(w http.ResponseWriter, r *http.Request) {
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

	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(params["q"]) != 1 {
		handleError(w, validation.ErrInvalidMessageSearchQuery)
		return
	}

	var beforeID *int64
	if before, exists := params["before_id"]; exists {
		if len(before) != 1 {
			handleError(w, conversation.ErrInvalidCursor)
			return
		}
		id, ok := parsePositiveID(before[0])
		if !ok {
			handleError(w, conversation.ErrInvalidCursor)
			return
		}
		beforeID = &id
	}

	page, err := h.conversationMessageService.Search(ctx, conversationID, currentUserID, params.Get("q"), beforeID)
	if err != nil {
		handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, dto.ToConversationMessagePageResponse(page))
}
