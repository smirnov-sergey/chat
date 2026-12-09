package service_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"chat/internal/model/conversation"
	"chat/internal/service"
)

func TestConversationServiceListPendingGroupInvitations(t *testing.T) {
	ctx := t.Context()
	want := []conversation.GroupInvitation{{ConversationID: 7, GroupName: "Семья"}}
	repo := fakeConversationRepository{listPendingGroupInvitations: func(gotCtx context.Context, userID int64) ([]conversation.GroupInvitation, error) {
		if gotCtx != ctx || userID != 42 {
			t.Fatal("invitation list must use the caller's context and user ID")
		}
		return want, nil
	}}
	s := service.NewConversationService(nil, repo, nil, nil, nil, nil)
	got, err := s.ListPendingGroupInvitations(ctx, 42)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("list invitations = (%+v, %v), want %+v", got, err, want)
	}
}

func TestConversationServiceRespondToInvitation(t *testing.T) {
	for _, tt := range []struct {
		name        string
		response    conversation.InvitationStatus
		joined      bool
		storeError  error
		wantSignals int
	}{
		{"accepted", conversation.InvitationStatusAccepted, true, nil, 1},
		{"accepted again", conversation.InvitationStatusAccepted, false, nil, 0},
		{"declined", conversation.InvitationStatusDeclined, false, nil, 0},
		{"full group", conversation.InvitationStatusAccepted, false, conversation.ErrMemberLimit, 0},
		{"store failure", conversation.InvitationStatusAccepted, true, errors.New("database unavailable"), 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			calls, signals := 0, 0
			store := fakeConversationGroupStore{respondToInvitation: func(gotCtx context.Context, id, userID int64, response conversation.InvitationStatus) (bool, error) {
				if gotCtx != ctx || id != 7 || userID != 42 || response != tt.response || signals != 0 {
					t.Fatal("store must receive the caller's context, IDs and response before notification")
				}
				calls++
				return tt.joined, tt.storeError
			}}
			subscriptions := fakeConversationSubscriptions(func(userIDs []int64) {
				if !slices.Equal(userIDs, []int64{42}) {
					t.Fatalf("notified users = %v, want the new member", userIDs)
				}
				signals++
			})
			s := service.NewConversationService(nil, nil, nil, nil, store, subscriptions)
			if err := s.RespondToInvitation(ctx, 7, 42, tt.response); !errors.Is(err, tt.storeError) || calls != 1 || signals != tt.wantSignals {
				t.Fatalf("response = %v, calls = %d, signals = %d, want %v, 1, %d", err, calls, signals, tt.storeError, tt.wantSignals)
			}
		})
	}
}
