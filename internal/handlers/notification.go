package handlers

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"chat/internal/dto"
	"chat/internal/model/notification"
	"chat/internal/model/session"
)

type NotificationService interface {
	ListPageByRecipient(ctx context.Context, currentUserID int64, before *notification.Cursor) (*notification.Page, error)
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

	before, err := parseNotificationCursor(r.URL.RawQuery)
	if err != nil {
		handleError(w, err)
		return
	}

	page, err := h.notificationService.ListPageByRecipient(ctx, currentUserID, before)
	if err != nil {
		handleError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, dto.ToNotificationPageResponse(page))
}

func parseNotificationCursor(rawQuery string) (*notification.Cursor, error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, notification.ErrInvalidCursor
	}

	ids, hasID := query["before_id"]
	timestamps, hasTimestamp := query["before_created_at"]
	if !hasID && !hasTimestamp {
		return nil, nil
	}

	if len(ids) != 1 || len(timestamps) != 1 {
		return nil, notification.ErrInvalidCursor
	}

	id, ok := parsePositiveID(ids[0])
	if !ok {
		return nil, notification.ErrInvalidCursor
	}

	createdAt, err := time.Parse(time.RFC3339Nano, timestamps[0])
	if err != nil || createdAt.IsZero() {
		return nil, notification.ErrInvalidCursor
	}

	return &notification.Cursor{ID: id, CreatedAt: createdAt.UTC()}, nil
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
