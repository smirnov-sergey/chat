//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/events"
	"chat/internal/handlers"
	"chat/internal/model/session"
	"chat/internal/model/user"
	"chat/internal/repository"
	"chat/internal/router"
	"chat/internal/service"
	"chat/internal/validation"
)

func TestUserSearchHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, _ := conversationTestDB(t, ctx)
	repo := repository.NewUserRepository(db)
	const lifetime = 7 * 24 * time.Hour
	sessions, err := service.NewSessionService(repository.NewSessionRepository(db), lifetime, &events.Subscriptions{})
	if err != nil {
		t.Fatal(err)
	}
	users, err := service.NewUserService(repo, nil, nil, sessions, nil, nil, lifetime)
	if err != nil {
		t.Fatal(err)
	}
	appRouter := router.New(handlers.NewUserHandler(users, false, 5*1024*1024), nil, nil, nil, nil)
	h := handlers.CrossOriginProtectionMiddleware()(handlers.AuthRateLimitMiddleware()(handlers.SessionMiddleware(sessions)(appRouter)))

	now := time.Now().UTC()
	create := func(username string) dto.UserSearchResultResponse {
		t.Helper()
		u := user.User{
			Username:     username,
			Name:         "Имя " + username,
			PasswordHash: "private-stored-hash",
			CreatedAt:    now,
			UpdatedAt:    now,
		}
		if err := repo.Create(ctx, &u); err != nil {
			t.Fatal(err)
		}
		return dto.UserSearchResultResponse{ID: u.ID, Username: u.Username, Name: u.Name}
	}
	var matches [13]dto.UserSearchResultResponse
	for i := len(matches) - 1; i >= 0; i-- {
		matches[i] = create(fmt.Sprintf("alex_%02d", i))
	}
	other := create("alexx10")
	create("xalex_10")
	ownerToken, err := sessions.Create(ctx, matches[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	otherToken, err := sessions.Create(ctx, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	before, err := sessions.Authenticate(ctx, ownerToken.Value)
	if err != nil {
		t.Fatal(err)
	}

	request := func(t *testing.T, rawQuery, token string, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/users/search?"+rawQuery+fmt.Sprintf("&user_id=%d", other.ID), nil).WithContext(ctx)
		req.Header.Set("X-User-ID", fmt.Sprint(other.ID))
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "chat_session", Value: token})
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != wantStatus {
			t.Fatalf("search status = %d, want %d; body = %s", rec.Code, wantStatus, rec.Body.String())
		}
		if rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "" {
			t.Fatalf("unexpected search response headers: %v", rec.Header())
		}
		return rec
	}

	for _, tt := range []struct {
		name   string
		prefix string
		token  string
		want   []dto.UserSearchResultResponse
	}{
		{"normalized prefix and limit", "  ALEx_  ", ownerToken.Value, matches[1:11]},
		{"literal underscore and prefix only", "alex_1", ownerToken.Value, matches[10:]},
		{"current user excluded", "alex_00", ownerToken.Value, []dto.UserSearchResultResponse{}},
		{"different current user", "alex_00", otherToken.Value, matches[:1]},
		{"exact match", "alex_12", ownerToken.Value, matches[12:]},
		{"no matches", "missing", ownerToken.Value, []dto.UserSearchResultResponse{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := request(t, "q="+url.QueryEscape(tt.prefix), tt.token, http.StatusOK)
			var got []dto.UserSearchResultResponse
			decoder := json.NewDecoder(rec.Body)
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&got); err != nil {
				t.Fatal(err)
			}
			if got == nil || !slices.Equal(got, tt.want) {
				t.Fatalf("search results = %+v, want %+v", got, tt.want)
			}
		})
	}

	assertError := func(t *testing.T, rec *httptest.ResponseRecorder, want error) {
		t.Helper()
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body) != 1 || body["error"] != want.Error() {
			t.Fatalf("error response = %q, want %q", rec.Body.String(), want.Error())
		}
	}
	for _, query := range []string{"", "q=", "q=ab", "q=" + strings.Repeat("a", 33), "q=%FF", "q=alex%00", "q=alex%25", "q=%ZZ", "q=alex&q=anna"} {
		t.Run("invalid query "+query, func(t *testing.T) {
			assertError(t, request(t, query, ownerToken.Value, http.StatusBadRequest), validation.ErrInvalidUsername)
		})
	}
	after, err := sessions.Authenticate(ctx, ownerToken.Value)
	if err != nil {
		t.Fatal(err)
	}
	if !after.CreatedAt.Equal(before.CreatedAt) || !after.ExpiresAt.Equal(before.ExpiresAt) {
		t.Fatal("search must not extend the session")
	}
	if err := sessions.Logout(ctx, ownerToken.Value); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE sessions SET expires_at = created_at + INTERVAL '1 microsecond' WHERE user_id = $1", other.ID); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, token string }{
		{"missing session", ""},
		{"invalid session", "malformed"},
		{"revoked session", ownerToken.Value},
		{"expired session", otherToken.Value},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assertError(t, request(t, "q=alex", tt.token, http.StatusUnauthorized), session.ErrInvalid)
		})
	}
}
