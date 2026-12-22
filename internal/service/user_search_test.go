package service_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"chat/internal/model/user"
	"chat/internal/service"
	"chat/internal/validation"
)

func TestUserServiceSearchByUsername(t *testing.T) {
	results := []user.SearchResult{{ID: 10, Username: "alex_1", Name: "Алексей"}}
	for _, tt := range []struct {
		name   string
		input  string
		prefix string
		want   []user.SearchResult
	}{
		{"normalize", "  AlEx_  ", "alex_", results},
		{"minimum length", "ale", "ale", results},
		{"maximum length", strings.Repeat("a", 32), strings.Repeat("a", 32), []user.SearchResult{}},
		{"digits and underscore", "123_", "123_", []user.SearchResult{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			calls := 0
			repo := fakeUserRepository{searchByUsername: func(gotCtx context.Context, currentUserID int64, prefix string) ([]user.SearchResult, error) {
				calls++
				if gotCtx != ctx || currentUserID != 42 || prefix != tt.prefix {
					t.Fatalf("unexpected search arguments: user ID = %d, prefix = %q", currentUserID, prefix)
				}
				return tt.want, nil
			}}
			s, err := service.NewUserService(repo, nil, nil, nil, nil, nil, 7*24*time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.SearchByUsername(ctx, 42, tt.input)
			if err != nil || got == nil || !slices.Equal(got, tt.want) || calls != 1 {
				t.Fatalf("search = (%v, %v), calls = %d; want %v and one call", got, err, calls, tt.want)
			}
		})
	}
}

func TestUserServiceSearchByUsernameRejectsInvalidPrefix(t *testing.T) {
	s, err := service.NewUserService(fakeUserRepository{}, nil, nil, nil, nil, nil, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"", "  ", "ab", strings.Repeat("a", 33), "алекс", "alex%", "al ex", "alex\x00", "alex-"} {
		t.Run(prefix, func(t *testing.T) {
			got, err := s.SearchByUsername(t.Context(), 42, prefix)
			if got != nil || !errors.Is(err, validation.ErrInvalidUsername) {
				t.Fatalf("search = (%v, %v), want invalid username error", got, err)
			}
		})
	}
}

func TestUserServiceSearchByUsernameRepositoryError(t *testing.T) {
	want := errors.New("database unavailable")
	repo := fakeUserRepository{searchByUsername: func(context.Context, int64, string) ([]user.SearchResult, error) {
		return nil, want
	}}
	s, err := service.NewUserService(repo, nil, nil, nil, nil, nil, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.SearchByUsername(t.Context(), 42, "alex")
	if got != nil || !errors.Is(err, want) {
		t.Fatalf("search = (%v, %v), want %v", got, err, want)
	}
}

func TestUserServiceSearchByUsernameCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s, err := service.NewUserService(fakeUserRepository{}, nil, nil, nil, nil, nil, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.SearchByUsername(ctx, 42, "alex")
	if got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("search = (%v, %v), want canceled context error", got, err)
	}
}
