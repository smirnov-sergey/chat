package handlers

import (
	"context"
	"net/http"

	"chat/internal/dto"
	"chat/internal/model/notification"
	"chat/internal/model/session"
)

type NotificationService interface {
	ListByRecipient(ctx context.Context, currentUserID int64) ([]notification.Notification, error)
	MarkRead(ctx context.Context, currentUserID, notificationID int64) error
}

type NotificationHandler struct {
	notificationService NotificationService
}

func NewNotificationHandler(notificationService NotificationService) *NotificationHandler {
	return &NotificationHandler{notificationService: notificationService}
}

func (h *NotificationHandler) ListByRecipient(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	ctx := r.Context()
	currentUserID, ok := userIDFromContext(ctx)
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	notifications, err := h.notificationService.ListByRecipient(ctx, currentUserID)
	if err != nil {
		handleError(w, err)
		return
	}

	response := make([]dto.NotificationResponse, len(notifications))
	for i, item := range notifications {
		response[i] = dto.ToNotificationResponse(item)
	}

	writeJSON(w, http.StatusOK, response)
}

func (h *NotificationHandler) MarkRead(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	ctx := r.Context()
	currentUserID, ok := userIDFromContext(ctx)
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	notificationID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		handleError(w, errInvalidNotificationID)
		return
	}

	if err := h.notificationService.MarkRead(ctx, currentUserID, notificationID); err != nil {
		handleError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
