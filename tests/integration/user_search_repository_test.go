//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"chat/internal/model/user"
	"chat/internal/repository"
)

func TestUserRepositorySearchByUsername(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	repo := repository.NewUserRepository(db)
	now := time.Now().UTC()

	results := make(map[string]user.SearchResult)
	create := func(username string) {
		t.Helper()
		u := user.User{
			Username:     username,
			Name:         "Имя " + username,
			PasswordHash: "test-password-hash",
			CreatedAt:    now,
			UpdatedAt:    now,
		}
		if err := repo.Create(ctx, &u); err != nil {
			t.Fatal(err)
		}
		results[username] = user.SearchResult{ID: u.ID, Username: u.Username, Name: u.Name}
	}

	for _, username := range []string{"alex", "alex_1", "alexa", "alexander", "xalex"} {
		create(username)
	}
	for i := 12; i >= 1; i-- {
		create(fmt.Sprintf("limit_user_%02d", i))
	}
	limited := make([]user.SearchResult, 0, 10)
	for i := 2; i <= 11; i++ {
		limited = append(limited, results[fmt.Sprintf("limit_user_%02d", i)])
	}

	for _, tt := range []struct {
		name          string
		currentUserID int64
		prefix        string
		want          []user.SearchResult
	}{
		{"prefix ordered by username", ids[0], "alex", []user.SearchResult{results["alex"], results["alex_1"], results["alexa"], results["alexander"]}},
		{"literal underscore", ids[0], "alex_", []user.SearchResult{results["alex_1"]}},
		{"exclude current user", results["alex"].ID, "alex", []user.SearchResult{results["alex_1"], results["alexa"], results["alexander"]}},
		{"limit after excluding current user", results["limit_user_01"].ID, "limit_user_", limited},
		{"exact username", ids[0], "alexander", []user.SearchResult{results["alexander"]}},
		{"no matches", ids[0], "missing", []user.SearchResult{}},
		{"literal percent", ids[0], "alex%", []user.SearchResult{}},
		{"literal backslash", ids[0], `alex\`, []user.SearchResult{}},
		{"case sensitive", ids[0], "Alex", []user.SearchResult{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repo.SearchByUsername(ctx, tt.currentUserID, tt.prefix)
			if err != nil {
				t.Fatal(err)
			}
			if got == nil || !slices.Equal(got, tt.want) {
				t.Fatalf("search results = %+v, want %+v", got, tt.want)
			}
		})
	}

	canceled, stop := context.WithCancel(ctx)
	stop()
	got, err := repo.SearchByUsername(canceled, ids[0], "alex")
	if got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled search = (%v, %v)", got, err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	got, err = repo.SearchByUsername(ctx, ids[0], "alex")
	if got != nil || err == nil {
		t.Fatalf("closed database search = (%v, %v)", got, err)
	}
}
