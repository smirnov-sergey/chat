package handlers

import (
	"context"

	"chat/internal/model/session"
)

type sessionContextKey struct{}
type requestIDContextKey struct{}

func userIDFromContext(ctx context.Context) (int64, bool) {
	currentSession, ok := sessionFromContext(ctx)
	if !ok {
		return 0, false
	}
	return currentSession.UserID, true
}

func sessionFromContext(ctx context.Context) (*session.Session, bool) {
	currentSession, ok := ctx.Value(sessionContextKey{}).(*session.Session)
	return currentSession, ok && currentSession != nil
}
