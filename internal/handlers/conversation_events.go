package handlers

import (
	"context"
	"io"
	"net/http"
	"time"

	"chat/internal/events"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
)

const (
	conversationEventWriteTimeout = 5 * time.Second
	conversationHeartbeatInterval = 15 * time.Second
)

type ConversationEventsAccess interface {
	GetByID(ctx context.Context, conversationID, currentUserID int64) (*conversation.Conversation, error)
}

type ConversationEventsHandler struct {
	access        ConversationEventsAccess
	sessions      SessionAuthenticator
	subscriptions *events.Subscriptions
	shutdown      <-chan struct{}
}

func NewConversationEventsHandler(
	access ConversationEventsAccess,
	sessions SessionAuthenticator,
	subscriptions *events.Subscriptions,
	shutdown <-chan struct{},
) *ConversationEventsHandler {
	return &ConversationEventsHandler{
		access:        access,
		sessions:      sessions,
		subscriptions: subscriptions,
		shutdown:      shutdown,
	}
}

func (h *ConversationEventsHandler) Stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	ctx := r.Context()
	currentSession, ok := sessionFromContext(ctx)
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}
	conversationID, ok := parsePositiveID(r.PathValue("id"))
	if !ok {
		handleError(w, errInvalidConversationID)
		return
	}

	var signals, deletionSignals, editSignals <-chan struct{}
	if r.Method != http.MethodHead {
		// Регистрируем поток до проверки сессии и участия, чтобы отзыв мог его закрыть.
		var unsubscribe func()
		signals, unsubscribe = h.subscriptions.Subscribe(conversationID, currentSession.UserID, currentSession.TokenHash)
		defer unsubscribe()

		deletionSignals, unsubscribe = h.subscriptions.SubscribeMessageDeletions(conversationID, currentSession.UserID, currentSession.TokenHash)
		defer unsubscribe()

		editSignals, unsubscribe = h.subscriptions.SubscribeMessageEdits(conversationID, currentSession.UserID, currentSession.TokenHash)
		defer unsubscribe()

		if _, err := authenticateSession(r, h.sessions); err != nil {
			handleError(w, err)
			return
		}
	}

	if _, err := h.access.GetByID(ctx, conversationID, currentSession.UserID); err != nil {
		if !time.Now().Before(currentSession.ExpiresAt) {
			err = session.ErrInvalid
		}

		handleError(w, err)
		return
	}

	h.serveStream(w, r, currentSession.ExpiresAt, signals, deletionSignals, editSignals, "messages_changed")
}

func (h *ConversationEventsHandler) StreamList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	currentSession, ok := sessionFromContext(r.Context())
	if !ok {
		handleError(w, session.ErrInvalid)
		return
	}

	var signals <-chan struct{}
	if r.Method != http.MethodHead {
		// Регистрируем поток до повторной проверки сессии, чтобы отзыв мог его закрыть.
		var unsubscribe func()
		signals, unsubscribe = h.subscriptions.SubscribeList(currentSession.UserID, currentSession.TokenHash)
		defer unsubscribe()

		if _, err := authenticateSession(r, h.sessions); err != nil {
			handleError(w, err)
			return
		}
	}

	h.serveStream(w, r, currentSession.ExpiresAt, signals, nil, nil, "conversations_changed")
}

func (h *ConversationEventsHandler) serveStream(w http.ResponseWriter, r *http.Request, expiresAt time.Time, signals, deletionSignals, editSignals <-chan struct{}, eventName string) {
	if !time.Now().Before(expiresAt) {
		handleError(w, session.ErrInvalid)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")

	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}

	ctx, cancel := context.WithDeadline(r.Context(), expiresAt)
	defer cancel()

	controller := http.NewResponseController(w)
	if err := controller.SetWriteDeadline(time.Time{}); err != nil {
		handleError(w, err)
		return
	}
	defer func() {
		// net/http может дописать завершение ответа после возврата обработчика.
		_ = controller.SetWriteDeadline(time.Now().Add(conversationEventWriteTimeout))
	}()

	heartbeat := time.NewTicker(conversationHeartbeatInterval)
	defer heartbeat.Stop()

	eventFrame := "event: " + eventName + "\ndata: {}\n\n"
	frame := ": connected\n\n"
	for ctx.Err() == nil {
		if err := writeConversationEvent(w, controller, frame, expiresAt); err != nil {
			recordHTTPError(w, "write_conversation_event", err)
			return
		}

		select {
		case <-ctx.Done():
			return
		case <-h.shutdown:
			return
		case _, open := <-signals:
			if !open {
				return
			}
			frame = eventFrame
		case _, open := <-deletionSignals:
			if !open {
				return
			}
			frame = "event: messages_deleted\ndata: {}\n\n"
		case _, open := <-editSignals:
			if !open {
				return
			}
			frame = "event: messages_edited\ndata: {}\n\n"
		case <-heartbeat.C:
			frame = ": heartbeat\n\n"
		}
	}
}

func writeConversationEvent(w http.ResponseWriter, controller *http.ResponseController, frame string, expiresAt time.Time) error {
	deadline := time.Now().Add(conversationEventWriteTimeout)
	if expiresAt.Before(deadline) {
		deadline = expiresAt
	}

	if err := controller.SetWriteDeadline(deadline); err != nil {
		return err
	}

	if _, err := io.WriteString(w, frame); err != nil {
		return err
	}

	if err := controller.Flush(); err != nil {
		return err
	}

	return controller.SetWriteDeadline(time.Time{})
}
