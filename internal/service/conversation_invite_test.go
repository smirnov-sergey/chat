package service_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"slices"
	"testing"

	"chat/internal/events"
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
		name       string
		members    []int64
		storeError error
	}{
		{"new member", []int64{10, 42}, nil},
		{"existing member", nil, nil},
		{"revoked invite", nil, conversation.ErrNotFound},
		{"group full", nil, conversation.ErrMemberLimit},
		{"store failure", []int64{10, 42}, errors.New("database unavailable")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			group := &conversation.Group{Conversation: conversation.Conversation{ID: 7}}
			var subscriptions events.Subscriptions
			messages, unsubscribe := subscriptions.Subscribe(group.ID, 10, []byte("owner-session"))
			defer unsubscribe()
			lists := make(map[int64]<-chan struct{})
			for _, userID := range []int64{10, 42, 99} {
				list, unsubscribe := subscriptions.SubscribeList(userID, []byte("list-session"))
				defer unsubscribe()
				lists[userID] = list
			}
			storeCalls := 0
			store := fakeConversationGroupStore{joinByInvite: func(gotCtx context.Context, userID int64, gotHash []byte) (*conversation.GroupResult, error) {
				if gotCtx != ctx || userID != 42 || !bytes.Equal(gotHash, hash[:]) {
					t.Fatal("join store must receive the caller's context, user ID and token hash")
				}
				if len(messages) != 0 || len(lists[10]) != 0 || len(lists[42]) != 0 || len(lists[99]) != 0 {
					t.Fatal("notification queued before the store returned")
				}
				storeCalls++
				cancel()
				return &conversation.GroupResult{Group: group, UserIDs: tt.members}, tt.storeError
			}}
			s := service.NewConversationService(nil, nil, nil, nil, store, &subscriptions)
			got, err := s.JoinByInvite(ctx, 42, token)
			wantGroup := group
			if tt.storeError != nil {
				wantGroup = nil
			}
			if got != wantGroup || !errors.Is(err, tt.storeError) || storeCalls != 1 {
				t.Fatalf("join = (%+v, %v), store calls = %d", got, err, storeCalls)
			}
			if got, want := len(messages) > 0, tt.storeError == nil && len(tt.members) > 0; got != want {
				t.Fatalf("message notification = %t, want %t", got, want)
			}
			for userID, list := range lists {
				if got, want := len(list) > 0, tt.storeError == nil && slices.Contains(tt.members, userID); got != want {
					t.Fatalf("list notification for user %d = %t, want %t", userID, got, want)
				}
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
