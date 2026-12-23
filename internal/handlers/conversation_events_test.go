package handlers_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"chat/internal/events"
	"chat/internal/handlers"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
	"chat/internal/router"
)

type eventSessionAuthenticator func(context.Context, string) (*session.Session, error)

func (auth eventSessionAuthenticator) Authenticate(ctx context.Context, token string) (*session.Session, error) {
	return auth(ctx, token)
}

func TestConversationEventsRequiresAccess(t *testing.T) {
	for _, tt := range []struct {
		name, id, token string
		expiresAt       time.Time
		status          int
		message         string
	}{
		{"missing session", "7", "", time.Time{}, http.StatusUnauthorized, session.ErrInvalid.Error()},
		{"invalid conversation ID", "0", "session-token", time.Time{}, http.StatusBadRequest, "invalid conversation ID"},
		{"nonparticipant", "7", "session-token", time.Time{}, http.StatusNotFound, conversation.ErrNotFound.Error()},
		{"session expired before response", "7", "session-token", time.Now().Add(-time.Second), http.StatusUnauthorized, session.ErrInvalid.Error()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var subscriptions events.Subscriptions
			access := fakeConversationService{getByID: func(_ context.Context, conversationID, userID int64) (*conversation.Conversation, error) {
				if conversationID != 7 || userID != 42 {
					t.Fatal("incorrect access check arguments")
				}
				return nil, conversation.ErrNotFound
			}}
			auth := conversationSessionAuthenticator{expiresAt: tt.expiresAt}
			stream := handlers.NewConversationEventsHandler(access, auth, &subscriptions, nil)
			handler := handlers.SessionMiddleware(auth)(http.HandlerFunc(stream.Stream))
			req := httptest.NewRequest(http.MethodGet, "/conversations/"+tt.id+"/events", nil)
			req.SetPathValue("id", tt.id)
			if tt.token != "" {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: tt.token})
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assertConversationError(t, rec, tt.status, tt.message)
		})
	}
}

func TestConversationEventsHead(t *testing.T) {
	access := fakeConversationService{getByID: func(context.Context, int64, int64) (*conversation.Conversation, error) {
		return &conversation.Conversation{ID: 7}, nil
	}}
	stream := handlers.NewConversationEventsHandler(access, nil, nil, nil)
	handler := handlers.SessionMiddleware(conversationSessionAuthenticator{})(router.New(nil, nil, nil, stream, nil))
	for _, path := range []string{"/conversations/7/events", "/conversations/events"} {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodHead, path, nil)
			req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/event-stream" || rec.Body.Len() != 0 {
				t.Fatalf("unexpected HEAD response: %d %v %q", rec.Code, rec.Header(), rec.Body.String())
			}
		})
	}
}

type conversationEventStep struct {
	frame  string
	notify func(*events.Subscriptions)
}

func TestConversationEventsStream(t *testing.T) {
	t.Run("messages", func(t *testing.T) {
		testConversationEventsStream(t, "/conversations/7/events",
			conversationEventStep{"event: messages_changed\ndata: {}\n\n", func(s *events.Subscriptions) { s.Notify(7) }},
			conversationEventStep{"event: messages_deleted\ndata: {}\n\n", func(s *events.Subscriptions) { s.NotifyMessageDeletions(7, []int64{42}) }},
			conversationEventStep{"event: messages_edited\ndata: {}\n\n", func(s *events.Subscriptions) { s.NotifyMessageEdits(7, []int64{42}) }},
			conversationEventStep{"event: messages_changed\ndata: {}\n\n", func(s *events.Subscriptions) { s.Notify(7) }},
		)
	})
	t.Run("list", func(t *testing.T) {
		testConversationEventsStream(t, "/conversations/events",
			conversationEventStep{"event: conversations_changed\ndata: {}\n\n", func(s *events.Subscriptions) {
				s.NotifyMessageDeletions(7, []int64{42})
				s.NotifyMessageEdits(7, []int64{42})
				s.NotifyLists([]int64{42})
			}},
		)
	})
}

func testConversationEventsStream(t *testing.T, path string, steps ...conversationEventStep) {
	t.Helper()
	var subscriptions events.Subscriptions
	access := fakeConversationService{getByID: func(_ context.Context, conversationID, userID int64) (*conversation.Conversation, error) {
		if conversationID != 7 || userID != 42 {
			return nil, conversation.ErrNotFound
		}
		return &conversation.Conversation{ID: conversationID}, nil
	}}
	shutdown := make(chan struct{})
	auth := conversationSessionAuthenticator{}
	stream := handlers.NewConversationEventsHandler(access, auth, &subscriptions, shutdown)
	mux := router.New(nil, nil, nil, stream, nil)
	handler := handlers.LoggingMiddleware(slog.New(slog.DiscardHandler))(
		handlers.SessionMiddleware(auth)(mux),
	)
	streamDone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(streamDone)
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	defer close(shutdown)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path+"?user_id=999", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-User-ID", "999")
	req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" ||
		response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("unexpected stream response: %d %v", response.StatusCode, response.Header)
	}
	assertFrame := func(want string) {
		t.Helper()
		frame := make([]byte, len(want))
		if _, err := io.ReadFull(response.Body, frame); err != nil || string(frame) != want {
			t.Fatalf("frame = %q, error = %v, want %q", frame, err, want)
		}
	}
	assertFrame(": connected\n\n")
	for _, step := range steps {
		step.notify(&subscriptions)
		assertFrame(step.frame)
	}

	cancel()
	select {
	case <-streamDone:
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not stop after the client disconnected")
	}
}

func TestConversationEventsCloseOnSessionExpiry(t *testing.T) {
	var subscriptions events.Subscriptions
	access := fakeConversationService{getByID: func(context.Context, int64, int64) (*conversation.Conversation, error) {
		return &conversation.Conversation{ID: 7}, nil
	}}
	expiresAt := time.Now().Add(time.Second)
	auth := conversationSessionAuthenticator{expiresAt: expiresAt}
	stream := handlers.NewConversationEventsHandler(access, auth, &subscriptions, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /conversations/{id}/events", stream.Stream)
	server := httptest.NewServer(handlers.SessionMiddleware(auth)(mux))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/conversations/7/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK || string(body) != ": connected\n\n" {
		t.Fatalf("event stream must end cleanly on expiry: status = %d, body = %q, error = %v", response.StatusCode, body, err)
	}
	if time.Now().Before(expiresAt) {
		t.Fatal("event stream ended before the session expired")
	}
}

func TestConversationEventsRevokedDuringAccessCheck(t *testing.T) {
	var subscriptions events.Subscriptions
	access := fakeConversationService{getByID: func(_ context.Context, conversationID, userID int64) (*conversation.Conversation, error) {
		// Проверка участия уже состоялась, но до её возврата подписка отозвана.
		subscriptions.NotifyMessageDeletions(conversationID, []int64{userID})
		subscriptions.NotifyMessageEdits(conversationID, []int64{userID})
		subscriptions.Revoke(conversationID, userID)
		return &conversation.Conversation{ID: conversationID}, nil
	}}
	auth := conversationSessionAuthenticator{}
	stream := handlers.NewConversationEventsHandler(access, auth, &subscriptions, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /conversations/{id}/events", stream.Stream)
	server := httptest.NewServer(handlers.SessionMiddleware(auth)(mux))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/conversations/7/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK || string(body) != ": connected\n\n" {
		t.Fatalf("revoked stream must close immediately: status = %d, body = %q, error = %v", response.StatusCode, body, err)
	}
}

func TestConversationEventsRechecksSessionAfterSubscribe(t *testing.T) {
	for _, path := range []string{"/conversations/7/events", "/conversations/events"} {
		t.Run(path, func(t *testing.T) {
			testConversationEventsRechecksSessionAfterSubscribe(t, path)
		})
	}
}

func testConversationEventsRechecksSessionAfterSubscribe(t *testing.T, path string) {
	t.Helper()
	for _, tt := range []struct {
		name     string
		revokeOn int
		status   int
		body     string
	}{
		{"logout before subscription", 1, http.StatusUnauthorized, `{"error":"invalid or expired session"}` + "\n"},
		{"logout during recheck", 2, http.StatusOK, ": connected\n\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var subscriptions events.Subscriptions
			storedSession := &session.Session{TokenHash: []byte("session-hash"), UserID: 42, ExpiresAt: time.Now().Add(time.Hour)}
			checks := 0
			auth := eventSessionAuthenticator(func(_ context.Context, _ string) (*session.Session, error) {
				checks++
				if checks > tt.revokeOn {
					return nil, session.ErrInvalid
				}
				if checks == tt.revokeOn {
					// Сессию прочитали, но logout завершился до возврата проверки.
					subscriptions.RevokeSession(storedSession.TokenHash)
				}
				return storedSession, nil
			})
			access := fakeConversationService{getByID: func(context.Context, int64, int64) (*conversation.Conversation, error) {
				return &conversation.Conversation{ID: 7}, nil
			}}
			stream := handlers.NewConversationEventsHandler(access, auth, &subscriptions, nil)
			mux := router.New(nil, nil, nil, stream, nil)
			server := httptest.NewServer(handlers.SessionMiddleware(auth)(mux))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
			response, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil || response.StatusCode != tt.status || string(body) != tt.body {
				t.Fatalf("status = %d, body = %q, error = %v; want %d and %q", response.StatusCode, body, err, tt.status, tt.body)
			}
		})
	}
}
