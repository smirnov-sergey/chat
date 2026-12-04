package handlers_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"chat/internal/handlers"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
	"chat/internal/model/user"
	"chat/internal/validation"
)

func conversationMembersRequest(id, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/conversations/"+id+"/members?user_id=999", strings.NewReader(body))
	req.SetPathValue("id", id)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "999")
	req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
	return req
}

func conversationMembersHandler(s handlers.ConversationService) http.Handler {
	return handlers.SessionMiddleware(conversationSessionAuthenticator{})(http.HandlerFunc(handlers.NewConversationHandler(s).AddMembers))
}

func TestConversationHandlerAddMembers(t *testing.T) {
	type traceKey struct{}
	ctx := context.WithValue(t.Context(), traceKey{}, "members")
	calls := 0
	s := fakeConversationService{addMembers: func(gotCtx context.Context, id, actor int64, names []string) error {
		calls++
		if gotCtx.Value(traceKey{}) != "members" || id != 7 || actor != 42 || !reflect.DeepEqual(names, []string{" ANNA ", "anna"}) {
			t.Fatal("incorrect service arguments")
		}
		return nil
	}}
	for range 2 {
		rec := httptest.NewRecorder()
		conversationMembersHandler(s).ServeHTTP(rec, conversationMembersRequest("7", `{"usernames":[" ANNA ","anna"]}`).WithContext(ctx))
		if rec.Code != 204 || rec.Body.Len() != 0 || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "" {
			t.Fatalf("unexpected response: %d %s", rec.Code, rec.Body.String())
		}
	}
	if calls != 2 {
		t.Fatalf("calls = %d", calls)
	}
}

func TestConversationHandlerAddMembersInvalidRequest(t *testing.T) {
	for _, id := range []string{"0", "-1", "abc", "9223372036854775808"} {
		rec := httptest.NewRecorder()
		conversationMembersHandler(nil).ServeHTTP(rec, conversationMembersRequest(id, "{"))
		assertConversationError(t, rec, 400, "invalid conversation ID")
	}
	for _, body := range []string{"", "null", "{", "[]", `{} {}`, `{"usernames":42}`, `{"usernames":[1]}`, `{"owner_user_id":999}`, string([]byte{0xff})} {
		rec := httptest.NewRecorder()
		conversationMembersHandler(nil).ServeHTTP(rec, conversationMembersRequest("7", body))
		assertConversationError(t, rec, 400, "invalid request body")
	}
	rec := httptest.NewRecorder()
	conversationMembersHandler(nil).ServeHTTP(rec, conversationMembersRequest("7", strings.Repeat(" ", (16<<10)+1)))
	assertConversationError(t, rec, 413, "request body too large")
	req := conversationMembersRequest("7", `{}`)
	req.Header.Set("Content-Type", "text/plain")
	rec = httptest.NewRecorder()
	conversationMembersHandler(nil).ServeHTTP(rec, req)
	assertConversationError(t, rec, 415, "Content-Type must be application/json")
}

func TestConversationHandlerAddMembersRequiresIdentity(t *testing.T) {
	for _, middleware := range []bool{false, true} {
		var handler http.Handler = http.HandlerFunc(handlers.NewConversationHandler(nil).AddMembers)
		if middleware {
			handler = conversationMembersHandler(nil)
		}
		req := conversationMembersRequest("invalid", "{")
		req.Header.Del("Cookie")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertConversationError(t, rec, 401, session.ErrInvalid.Error())
	}
}

func TestConversationHandlerAddMembersErrors(t *testing.T) {
	for _, tt := range []struct {
		err     error
		status  int
		message string
	}{
		{conversation.ErrOwnerRequired, 403, conversation.ErrOwnerRequired.Error()},
		{conversation.ErrMemberLimit, 409, conversation.ErrMemberLimit.Error()},
		{conversation.ErrInvalidMemberList, 400, conversation.ErrInvalidMemberList.Error()},
		{validation.ErrInvalidUsername, 400, validation.ErrInvalidUsername.Error()},
		{conversation.ErrNotFound, 404, conversation.ErrNotFound.Error()},
		{user.ErrNotFound, 404, user.ErrNotFound.Error()},
		{errors.New("private SQL details"), 500, "internal server error"},
	} {
		t.Run(tt.message, func(t *testing.T) {
			called := false
			s := fakeConversationService{addMembers: func(context.Context, int64, int64, []string) error {
				called = true
				return fmt.Errorf("service: %w", tt.err)
			}}
			rec := httptest.NewRecorder()
			conversationMembersHandler(s).ServeHTTP(rec, conversationMembersRequest("7", `{}`))
			assertConversationError(t, rec, tt.status, tt.message)
			if !called {
				t.Fatal("service must validate missing usernames")
			}
		})
	}
}
