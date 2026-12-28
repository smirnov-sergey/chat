package router_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chat/internal/handlers"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
	"chat/internal/router"
)

type fakeConversationService struct {
	listPendingGroupInvitations func(context.Context, int64) ([]conversation.GroupInvitation, error)
	respondToInvitation         func(context.Context, int64, int64, conversation.InvitationStatus) error

	createGroupInvite func(context.Context, int64, int64) (string, error)
	revokeGroupInvite func(context.Context, int64, int64) error
	joinByInvite      func(context.Context, int64, string) (*conversation.Group, error)
	createInvitations func(context.Context, int64, int64, []string) error
	removeMember      func(context.Context, int64, int64, int64) error
	createGroup       func(context.Context, int64, string, []string) (*conversation.Group, error)
	createPersonal    func(context.Context, int64) (*conversation.Conversation, error)
	listPageByUser    func(context.Context, int64, *conversation.ListCursor) (*conversation.ListPage, error)
	createDirect      func(context.Context, int64, string) (*conversation.Conversation, error)
	getByID           func(context.Context, int64, int64) (*conversation.Conversation, error)
	getGroupByID      func(context.Context, int64, int64) (*conversation.Group, error)
	renameGroup       func(context.Context, int64, int64, string) (*conversation.Group, error)
	transferOwnership func(context.Context, int64, int64, int64) (*conversation.Group, error)
}

func (fake fakeConversationService) ListPendingGroupInvitations(ctx context.Context, currentUserID int64) ([]conversation.GroupInvitation, error) {
	return fake.listPendingGroupInvitations(ctx, currentUserID)
}

func (fake fakeConversationService) RespondToInvitation(ctx context.Context, id, actorID int64, response conversation.InvitationStatus) error {
	return fake.respondToInvitation(ctx, id, actorID, response)
}

func (fake fakeConversationService) CreateGroupInvite(ctx context.Context, id, actorID int64) (string, error) {
	return fake.createGroupInvite(ctx, id, actorID)
}

func (fake fakeConversationService) RevokeGroupInvite(ctx context.Context, id, actorID int64) error {
	return fake.revokeGroupInvite(ctx, id, actorID)
}

func (fake fakeConversationService) JoinByInvite(ctx context.Context, userID int64, token string) (*conversation.Group, error) {
	return fake.joinByInvite(ctx, userID, token)
}

func (fake fakeConversationService) CreateInvitations(ctx context.Context, id, actor int64, usernames []string) error {
	return fake.createInvitations(ctx, id, actor, usernames)
}

func (fake fakeConversationService) RemoveMember(ctx context.Context, id, actorID, memberID int64) error {
	return fake.removeMember(ctx, id, actorID, memberID)
}

func (fake fakeConversationService) CreateGroup(ctx context.Context, id int64, name string, usernames []string) (*conversation.Group, error) {
	return fake.createGroup(ctx, id, name, usernames)
}

func (fake fakeConversationService) CreatePersonal(ctx context.Context, currentUserID int64) (*conversation.Conversation, error) {
	return fake.createPersonal(ctx, currentUserID)
}

func (fake fakeConversationService) ListPageByUser(ctx context.Context, currentUserID int64, before *conversation.ListCursor) (*conversation.ListPage, error) {
	return fake.listPageByUser(ctx, currentUserID, before)
}

func (fake fakeConversationService) CreateDirect(ctx context.Context, currentUserID int64, recipientUsername string) (*conversation.Conversation, error) {
	return fake.createDirect(ctx, currentUserID, recipientUsername)
}

func (fake fakeConversationService) GetByID(ctx context.Context, conversationID, currentUserID int64) (*conversation.Conversation, error) {
	return fake.getByID(ctx, conversationID, currentUserID)
}

func (fake fakeConversationService) GetGroupByID(ctx context.Context, id, userID int64) (*conversation.Group, error) {
	return fake.getGroupByID(ctx, id, userID)
}

func (fakeConversationService) ListGroupMembers(context.Context, int64, int64) ([]conversation.GroupMember, error) {
	panic("unexpected call to ListGroupMembers")
}

func (fake fakeConversationService) RenameGroup(ctx context.Context, id, userID int64, name string) (*conversation.Group, error) {
	return fake.renameGroup(ctx, id, userID, name)
}

func (fake fakeConversationService) TransferGroupOwnership(ctx context.Context, id, userID, newOwnerID int64) (*conversation.Group, error) {
	return fake.transferOwnership(ctx, id, userID, newOwnerID)
}

var _ handlers.ConversationService = fakeConversationService{}

func TestConversationDirectRoute(t *testing.T) {
	for _, tt := range []struct {
		name        string
		method      string
		path        string
		cookie      string
		crossOrigin bool
		status      int
		calls       int
	}{
		{"create", "POST", "/conversations/direct", "valid", false, 200, 1},
		{"missing session", "POST", "/conversations/direct", "", false, 401, 0},
		{"invalid session", "POST", "/conversations/direct", "invalid", false, 401, 0},
		{"cross origin", "POST", "/conversations/direct", "valid", true, 403, 0},
		{"non numeric conversation ID", "GET", "/conversations/direct", "valid", false, 400, 0},
		{"wrong path", "POST", "/conversations/direct/extra", "valid", false, 404, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			conversations := fakeConversationService{createDirect: func(ctx context.Context, userID int64, username string) (*conversation.Conversation, error) {
				calls++
				if userID != 42 || username != "anna" {
					t.Fatal("route must pass the verified identity and recipient to service")
				}
				return &conversation.Conversation{ID: 7, Type: conversation.TypeDirect}, nil
			}}
			sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
				if token != "valid" {
					return nil, session.ErrInvalid
				}
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(handlers.NewUserHandler(fakeUserService{}, true, 1024), handlers.NewConversationHandler(conversations), handlers.NewConversationMessageHandler(nil, 1024), nil, nil)
			handler := handlers.CrossOriginProtectionMiddleware()(handlers.SessionMiddleware(sessions)(appRouter))
			req := httptest.NewRequest(tt.method, tt.path+"?user_id=999", strings.NewReader(`{"recipient_username":"anna"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-User-ID", "999")
			if tt.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: tt.cookie})
			}
			if tt.crossOrigin {
				req.Header.Set("Origin", "https://other.example")
				req.Header.Set("Sec-Fetch-Site", "cross-site")
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.status || calls != tt.calls {
				t.Fatalf("status=%d, calls=%d; want %d and %d; body=%s", rec.Code, calls, tt.status, tt.calls, rec.Body.String())
			}
		})
	}
}

func TestConversationReadRoute(t *testing.T) {
	for _, tt := range []struct {
		name   string
		method string
		path   string
		cookie string
		status int
		calls  int
	}{
		{"read", "GET", "/conversations/7", "valid", 200, 1},
		{"missing session", "GET", "/conversations/7", "", 401, 0},
		{"invalid session", "GET", "/conversations/7", "invalid", 401, 0},
		{"invalid ID", "GET", "/conversations/abc", "valid", 400, 0},
		{"identity before ID", "GET", "/conversations/abc", "", 401, 0},
		{"wrong method", "POST", "/conversations/7", "valid", 405, 0},
		{"wrong path", "GET", "/conversations/7/extra", "valid", 404, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			conversations := fakeConversationService{getByID: func(ctx context.Context, conversationID, currentUserID int64) (*conversation.Conversation, error) {
				calls++
				if conversationID != 7 || currentUserID != 42 {
					t.Fatal("route must use the path ID and verified user ID")
				}
				return &conversation.Conversation{ID: 7, Type: conversation.TypeDirect}, nil
			}}
			sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
				if token != "valid" {
					return nil, session.ErrInvalid
				}
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(handlers.NewUserHandler(fakeUserService{}, true, 1024), handlers.NewConversationHandler(conversations), handlers.NewConversationMessageHandler(nil, 1024), nil, nil)
			handler := handlers.SessionMiddleware(sessions)(appRouter)
			req := httptest.NewRequest(tt.method, tt.path+"?user_id=999", nil)
			req.Header.Set("X-User-ID", "999")
			if tt.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: tt.cookie})
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.status || calls != tt.calls {
				t.Fatalf("status=%d, calls=%d; want %d and %d; body=%s", rec.Code, calls, tt.status, tt.calls, rec.Body.String())
			}
			if tt.status == http.StatusMethodNotAllowed && rec.Header().Get("Allow") != "GET, HEAD" {
				t.Fatalf("Allow=%q, want GET, HEAD", rec.Header().Get("Allow"))
			}
		})
	}
}
