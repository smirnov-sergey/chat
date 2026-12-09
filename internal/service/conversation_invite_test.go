package service_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"testing"

	"chat/internal/model/conversation"
	"chat/internal/service"
)

func TestConversationServiceCreateGroupInvite(t *testing.T) {
	ctx := t.Context()
	var hashes [][]byte
	store := fakeConversationGroupStore{setInviteTokenHash: func(gotCtx context.Context, groupID, actorID int64, hash []byte) error {
		if gotCtx != ctx || groupID != 7 || actorID != 42 || len(hash) != sha256.Size {
			t.Fatal("unexpected invitation store arguments")
		}
		hashes = append(hashes, bytes.Clone(hash))
		return nil
	}}
	s := service.NewConversationService(nil, nil, nil, nil, store, nil)
	for i := range 2 {
		token, err := s.CreateGroupInvite(ctx, 7, 42)
		if err != nil {
			t.Fatal(err)
		}
		rawToken, err := base64.RawURLEncoding.Strict().DecodeString(token)
		if err != nil || len(rawToken) != 32 {
			t.Fatalf("expected a URL-safe token of 32 random bytes, decode error = %v", err)
		}
		want := sha256.Sum256(rawToken)
		if len(hashes) != i+1 || !bytes.Equal(hashes[i], want[:]) {
			t.Fatal("each issue must store the hash of the returned token")
		}
	}
	if bytes.Equal(hashes[0], hashes[1]) {
		t.Fatal("reissuing must generate a new invitation token")
	}
}

func TestConversationServiceRevokeGroupInvite(t *testing.T) {
	ctx := t.Context()
	calls := 0
	store := fakeConversationGroupStore{setInviteTokenHash: func(gotCtx context.Context, groupID, actorID int64, hash []byte) error {
		if gotCtx != ctx || groupID != 7 || actorID != 42 || hash != nil {
			t.Fatal("revocation must clear the invite hash of the requested group")
		}
		calls++
		return nil
	}}
	s := service.NewConversationService(nil, nil, nil, nil, store, nil)
	if err := s.RevokeGroupInvite(ctx, 7, 42); err != nil || calls != 1 {
		t.Fatalf("revoke error = %v, store calls = %d, want (nil, 1)", err, calls)
	}
}

func TestConversationServiceGroupInviteFailures(t *testing.T) {
	for _, want := range []error{conversation.ErrOwnerRequired, conversation.ErrNotFound, errors.New("database unavailable")} {
		store := fakeConversationGroupStore{setInviteTokenHash: func(context.Context, int64, int64, []byte) error {
			return want
		}}
		s := service.NewConversationService(nil, nil, nil, nil, store, nil)
		token, err := s.CreateGroupInvite(t.Context(), 7, 42)
		if token != "" || !errors.Is(err, want) {
			t.Fatalf("failed issue returned a token or an unexpected error: %v, want %v", err, want)
		}
		if err := s.RevokeGroupInvite(t.Context(), 7, 42); !errors.Is(err, want) {
			t.Fatalf("revoke error = %v, want %v", err, want)
		}
	}
}

func TestConversationServiceJoinByInvite(t *testing.T) {
	rawToken := bytes.Repeat([]byte{1}, 32)
	token := base64.RawURLEncoding.EncodeToString(rawToken)
	hash := sha256.Sum256(rawToken)
	for _, tt := range []struct {
		name        string
		joined      bool
		storeError  error
		wantSignals int
	}{
		{"new member", true, nil, 1},
		{"existing member", false, nil, 0},
		{"revoked invite", false, conversation.ErrNotFound, 0},
		{"group full", false, conversation.ErrMemberLimit, 0},
		{"store failure", true, errors.New("database unavailable"), 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			group := &conversation.Group{Conversation: conversation.Conversation{ID: 7}}
			storeCalls, signals := 0, 0
			store := fakeConversationGroupStore{joinByInvite: func(gotCtx context.Context, userID int64, gotHash []byte) (*conversation.Group, bool, error) {
				if gotCtx != ctx || userID != 42 || !bytes.Equal(gotHash, hash[:]) {
					t.Fatal("join store must receive the caller's context, user ID and token hash")
				}
				if signals != 0 {
					t.Fatal("notification arrived before the store returned")
				}
				storeCalls++
				cancel()
				return group, tt.joined, tt.storeError
			}}
			subscriptions := fakeConversationSubscriptions(func(userIDs []int64) {
				signals++
				if len(userIDs) != 1 || userIDs[0] != 42 {
					t.Fatalf("notified users = %v, want the joining user", userIDs)
				}
			})
			s := service.NewConversationService(nil, nil, nil, nil, store, subscriptions)
			got, err := s.JoinByInvite(ctx, 42, token)
			wantGroup := group
			if tt.storeError != nil {
				wantGroup = nil
			}
			if got != wantGroup || !errors.Is(err, tt.storeError) || storeCalls != 1 || signals != tt.wantSignals {
				t.Fatalf("join = (%+v, %v), store calls = %d, signals = %d", got, err, storeCalls, signals)
			}
		})
	}
}

func TestConversationServiceJoinByInviteRejectsInvalidInput(t *testing.T) {
	s := service.NewConversationService(nil, nil, nil, nil, nil, nil)
	valid := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, token := range []string{"", "short", valid + "=", "!" + valid[1:], valid[:len(valid)-1] + "B"} {
		if got, err := s.JoinByInvite(t.Context(), 42, token); got != nil || !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("invalid token returned (%+v, %v), want not found", got, err)
		}
	}
	if got, err := s.JoinByInvite(t.Context(), 0, valid); got != nil || !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("invalid user ID returned (%+v, %v), want not found", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := s.JoinByInvite(ctx, 42, valid); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled join returned (%+v, %v), want context cancellation", got, err)
	}
}
