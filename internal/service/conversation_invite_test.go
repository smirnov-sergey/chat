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
