package service_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"chat/internal/events"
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
		name       string
		response   conversation.InvitationStatus
		memberIDs  []int64
		storeError error
	}{
		{"accepted", conversation.InvitationStatusAccepted, []int64{10, 42}, nil},
		{"accepted again", conversation.InvitationStatusAccepted, nil, nil},
		{"declined", conversation.InvitationStatusDeclined, nil, nil},
		{"full group", conversation.InvitationStatusAccepted, nil, conversation.ErrMemberLimit},
		{"store failure", conversation.InvitationStatusAccepted, []int64{10, 42}, errors.New("database unavailable")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			const conversationID, ownerID, inviteeID, outsiderID = 7, 10, 42, 99
			var subscriptions events.Subscriptions
			messages, unsubscribe := subscriptions.Subscribe(conversationID, ownerID, []byte("owner-session"))
			defer unsubscribe()
			lists := make(map[int64]<-chan struct{})
			for _, userID := range []int64{ownerID, inviteeID, outsiderID} {
				list, unsubscribe := subscriptions.SubscribeList(userID, []byte("list-session"))
				defer unsubscribe()
				lists[userID] = list
			}

			calls := 0
			store := fakeConversationGroupStore{respondToInvitation: func(gotCtx context.Context, id, userID int64, response conversation.InvitationStatus) ([]int64, error) {
				if gotCtx != ctx || id != conversationID || userID != inviteeID || response != tt.response {
					t.Fatal("store must receive the caller's context, IDs and response")
				}
				if len(messages) != 0 || len(lists[ownerID]) != 0 || len(lists[inviteeID]) != 0 || len(lists[outsiderID]) != 0 {
					t.Fatal("notification queued before the store returned")
				}
				calls++
				return tt.memberIDs, tt.storeError
			}}
			s := service.NewConversationService(nil, nil, nil, nil, store, &subscriptions)
			if err := s.RespondToInvitation(ctx, conversationID, inviteeID, tt.response); !errors.Is(err, tt.storeError) || calls != 1 {
				t.Fatalf("response = %v, calls = %d, want %v and 1", err, calls, tt.storeError)
			}
			if got, want := len(messages) > 0, tt.storeError == nil && len(tt.memberIDs) > 0; got != want {
				t.Fatalf("message notification = %t, want %t", got, want)
			}
			for userID, list := range lists {
				if got, want := len(list) > 0, tt.storeError == nil && slices.Contains(tt.memberIDs, userID); got != want {
					t.Fatalf("list notification for user %d = %t, want %t", userID, got, want)
				}
			}
		})
	}
}
