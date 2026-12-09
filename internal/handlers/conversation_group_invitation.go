package handlers

import (
	"net/http"

	"chat/internal/dto"
	"chat/internal/model/session"
)

const maxConversationInvitationBodyBytes = 4 << 10
const maxConversationInvitationCreateBodyBytes = 16 << 10

func (h *ConversationHandler) CreateInvitations(w http.ResponseWriter, r *http.Request) {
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

	var request *dto.ConversationGroupInvitationCreateRequest
	if err := decodeJSONRequest(w, r, maxConversationInvitationCreateBodyBytes, &request); err != nil {
		handleError(w, err)
		return
	}

	if request == nil {
		handleError(w, errInvalidRequestBody)
		return
	}

	if err := h.conversationService.CreateInvitations(r.Context(), conversationID, currentUserID, request.Usernames); err != nil {
		handleError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *ConversationHandler) ListPendingGroupInvitations(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	currentUserID, ok := userIDFromContext(r.Context())
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	invitations, err := h.conversationService.ListPendingGroupInvitations(r.Context(), currentUserID)
	if err != nil {
		handleError(w, err)
		return
	}

	response := make([]dto.ConversationGroupInvitationResponse, len(invitations))
	for i, invitation := range invitations {
		response[i] = dto.ToConversationGroupInvitationResponse(invitation)
	}

	writeJSON(w, http.StatusOK, response)
}

func (h *ConversationHandler) RespondToInvitation(w http.ResponseWriter, r *http.Request) {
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

	var request *dto.ConversationGroupInvitationUpdateRequest
	if err := decodeJSONRequest(w, r, maxConversationInvitationBodyBytes, &request); err != nil {
		handleError(w, err)
		return
	}

	if request == nil {
		handleError(w, errInvalidRequestBody)
		return
	}

	if err := h.conversationService.RespondToInvitation(r.Context(), conversationID, currentUserID, request.Status); err != nil {
		handleError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
