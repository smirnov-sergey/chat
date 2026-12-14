package service_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"chat/internal/events"
	"chat/internal/model/conversation"
	"chat/internal/model/user"
	"chat/internal/service"
	"chat/internal/validation"
)

func TestConversationServiceRemoveMember(t *testing.T) {
	dbError := errors.New("database unavailable")
	for _, tt := range []struct {
		name      string
		actorID   int64
		memberID  int64
		remaining []int64
		storeErr  error
	}{
		{name: "leave", actorID: 20, memberID: 20, remaining: []int64{10, 30}},
		{name: "remove another member", actorID: 10, memberID: 20, remaining: []int64{10, 30}},
		{name: "owner cannot leave", actorID: 10, memberID: 10, storeErr: conversation.ErrOwnerCannotLeave},
		{name: "owner required", actorID: 20, memberID: 30, storeErr: conversation.ErrOwnerRequired},
		{name: "not found", actorID: 10, memberID: 30, storeErr: conversation.ErrNotFound},
		{name: "store failure", actorID: 20, memberID: 20, remaining: []int64{10, 30}, storeErr: dbError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			var subscriptions events.Subscriptions
			signals, unsubscribe := subscriptions.Subscribe(7, tt.memberID, []byte("member-session-hash"))
			defer unsubscribe()
			listSignals, unsubscribeList := subscriptions.SubscribeList(tt.memberID, []byte("member-session-hash"))
			defer unsubscribeList()
			ownerMessages, unsubscribeOwner := subscriptions.Subscribe(7, 10, []byte("owner-session-hash"))
			defer unsubscribeOwner()
			lists := make(map[int64]<-chan struct{})
			for _, userID := range []int64{10, 30, 99} {
				list, unsubscribe := subscriptions.SubscribeList(userID, []byte("list-session-hash"))
				defer unsubscribe()
				lists[userID] = list
			}
			calls := 0
			store := fakeConversationGroupStore{
				removeMember: func(gotCtx context.Context, id, actorID, memberID int64) ([]int64, error) {
					calls++
					if gotCtx != ctx || id != 7 || actorID != tt.actorID || memberID != tt.memberID {
						t.Fatalf("unexpected store arguments: group=%d, actor=%d, member=%d", id, actorID, memberID)
					}
					select {
					case <-signals:
						t.Fatal("subscription changed before the store returned")
					case <-listSignals:
						t.Fatal("list notification arrived before the store returned")
					case <-ownerMessages:
						t.Fatal("history notification arrived before the store returned")
					default:
					}
					for userID, list := range lists {
						if len(list) != 0 {
							t.Fatalf("list notification for %d arrived before the store returned", userID)
						}
					}
					return tt.remaining, tt.storeErr
				},
			}
			s := service.NewConversationService(nil, nil, nil, nil, store, &subscriptions)
			if err := s.RemoveMember(ctx, 7, tt.actorID, tt.memberID); !errors.Is(err, tt.storeErr) {
				t.Fatalf("error = %v, want %v", err, tt.storeErr)
			}
			if calls != 1 {
				t.Fatalf("store calls = %d, want 1", calls)
			}
			select {
			case _, open := <-signals:
				if open || tt.storeErr != nil {
					t.Fatal("subscription must close only after successful removal")
				}
			default:
				if tt.storeErr == nil {
					t.Fatal("successful removal did not close the subscription")
				}
			}
			select {
			case _, open := <-listSignals:
				if !open || tt.storeErr != nil {
					t.Fatal("only successful removal must notify the member's open list")
				}
			default:
				if tt.storeErr == nil {
					t.Fatal("successful removal did not notify the member's list")
				}
			}
			if got, want := len(ownerMessages) > 0, tt.storeErr == nil && len(tt.remaining) > 0; got != want {
				t.Fatalf("remaining member's history notification = %t, want %t", got, want)
			}
			for userID, list := range lists {
				if got, want := len(list) > 0, tt.storeErr == nil && slices.Contains(tt.remaining, userID); got != want {
					t.Fatalf("list notification for %d = %t, want %t", userID, got, want)
				}
			}
		})
	}
}

func TestConversationServiceRemoveMemberRejectsInvalidInput(t *testing.T) {
	s := service.NewConversationService(nil, nil, nil, nil, nil, nil)
	for _, ids := range [][3]int64{{0, 10, 20}, {7, -1, 20}, {7, 10, 0}} {
		if err := s.RemoveMember(t.Context(), ids[0], ids[1], ids[2]); !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("IDs %v: error = %v, want ErrNotFound", ids, err)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.RemoveMember(ctx, 7, 10, 20); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestConversationServiceCreateInvitations(t *testing.T) {
	for _, count := range []int{1, 50} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			ctx := t.Context()
			names := make([]string, count)
			normalized := make([]string, count)
			ids := make([]int64, count)
			for i := range names {
				names[i] = fmt.Sprintf(" USER_%d ", i)
				normalized[i] = fmt.Sprintf("user_%d", i)
				ids[i] = int64(10 + i)
			}
			original := append([]string(nil), names...)
			var calls []string
			repo := fakeConversationRepository{getGroupByIDForUser: func(gotCtx context.Context, id, actor int64) (*conversation.Group, error) {
				if gotCtx != ctx || id != 7 || actor != 10 {
					t.Fatal("incorrect access arguments")
				}
				calls = append(calls, "access")
				return &conversation.Group{OwnerUserID: 10}, nil
			}}
			users := fakeConversationUsers{getIDsByUsernames: func(gotCtx context.Context, got []string) ([]int64, error) {
				if gotCtx != ctx || !reflect.DeepEqual(got, normalized) {
					t.Fatal("incorrect batch lookup")
				}
				calls = append(calls, "lookup")
				result := make([]int64, count)
				for i := range result {
					result[count-1-i] = ids[i]
				}
				return result, nil
			}}
			store := fakeConversationGroupStore{createInvitations: func(gotCtx context.Context, id, actor int64, got []int64, createdAt time.Time) error {
				sortedIDs := slices.Clone(got)
				slices.Sort(sortedIDs)
				if gotCtx != ctx || id != 7 || actor != 10 || !reflect.DeepEqual(sortedIDs, ids) || createdAt.IsZero() || createdAt.Location() != time.UTC {
					t.Fatal("incorrect store arguments")
				}
				calls = append(calls, "store")
				return nil
			}}
			for range 2 {
				if err := service.NewConversationService(users, repo, nil, nil, store, nil).CreateInvitations(ctx, 7, 10, names); err != nil {
					t.Fatal(err)
				}
			}
			if !reflect.DeepEqual(names, original) || !reflect.DeepEqual(calls, []string{"access", "lookup", "store", "access", "lookup", "store"}) {
				t.Fatalf("input changed or incorrect calls: %v", calls)
			}
		})
	}
}

func TestConversationServiceCreateInvitationsDoesNotNotifyLists(t *testing.T) {
	repo := fakeConversationRepository{getGroupByIDForUser: func(context.Context, int64, int64) (*conversation.Group, error) {
		return &conversation.Group{OwnerUserID: 10}, nil
	}}
	users := fakeConversationUsers{getIDsByUsernames: func(_ context.Context, names []string) ([]int64, error) {
		if !reflect.DeepEqual(names, []string{"anna", "boris"}) {
			t.Fatalf("lookup names = %v", names)
		}
		return []int64{20, 30}, nil
	}}
	var subscriptions events.Subscriptions
	firstSignals, unsubscribeFirst := subscriptions.SubscribeList(20, []byte("first-session-hash"))
	defer unsubscribeFirst()
	secondSignals, unsubscribeSecond := subscriptions.SubscribeList(30, []byte("second-session-hash"))
	defer unsubscribeSecond()
	store := fakeConversationGroupStore{createInvitations: func(_ context.Context, _, _ int64, ids []int64, _ time.Time) error {
		if !slices.Equal(ids, []int64{20, 30}) {
			t.Fatalf("IDs = %v", ids)
		}
		return nil
	}}
	s := service.NewConversationService(users, repo, nil, nil, store, &subscriptions)
	names := []string{"anna", "\u2003 ANNA \n", "boris"}
	for range 2 {
		if err := s.CreateInvitations(t.Context(), 7, 10, names); err != nil {
			t.Fatal(err)
		}
		select {
		case <-firstSignals:
			t.Fatal("invitation sent a list notification to the first recipient")
		case <-secondSignals:
			t.Fatal("invitation sent a list notification to the second recipient")
		default:
		}
	}
}

func TestConversationServiceCreateInvitationsFailures(t *testing.T) {
	dbError := errors.New("database unavailable")
	for _, tt := range []struct {
		name                                 string
		id, actor, owner                     int64
		names                                []string
		accessError, lookupError, storeError error
		cancelAt                             string
		want                                 error
		calls                                []string
	}{
		{name: "invalid conversation", id: 0, actor: 10, want: conversation.ErrNotFound},
		{name: "invalid actor", id: 7, actor: -1, want: conversation.ErrNotFound},
		{name: "canceled", id: 7, actor: 10, cancelAt: "before", want: context.Canceled},
		{name: "outsider", id: 7, actor: 10, accessError: conversation.ErrNotFound, want: conversation.ErrNotFound, calls: []string{"access"}},
		{name: "access failure", id: 7, actor: 10, accessError: dbError, want: dbError, calls: []string{"access"}},
		{name: "not owner", id: 7, actor: 10, owner: 20, want: conversation.ErrOwnerRequired, calls: []string{"access"}},
		{name: "empty list", id: 7, actor: 10, owner: 10, want: conversation.ErrInvalidInviteeList, calls: []string{"access"}},
		{name: "oversized list", id: 7, actor: 10, owner: 10, names: make([]string, 51), want: conversation.ErrInvalidInviteeList, calls: []string{"access"}},
		{name: "invalid username", id: 7, actor: 10, owner: 10, names: []string{"anna", "!"}, want: validation.ErrInvalidUsername, calls: []string{"access"}},
		{name: "cancel after access", id: 7, actor: 10, owner: 10, cancelAt: "access", want: context.Canceled, calls: []string{"access"}},
		{name: "lookup failure", id: 7, actor: 10, owner: 10, names: []string{"anna"}, lookupError: dbError, want: dbError, calls: []string{"access", "lookup"}},
		{name: "missing user", id: 7, actor: 10, owner: 10, names: []string{"anna", "missing"}, want: user.ErrNotFound, calls: []string{"access", "lookup"}},
		{name: "cancel after lookup", id: 7, actor: 10, owner: 10, names: []string{"anna"}, cancelAt: "lookup", want: context.Canceled, calls: []string{"access", "lookup"}},
		{name: "owner changed", id: 7, actor: 10, owner: 10, names: []string{"anna"}, storeError: conversation.ErrOwnerRequired, want: conversation.ErrOwnerRequired, calls: []string{"access", "lookup", "store"}},
		{name: "store failure", id: 7, actor: 10, owner: 10, names: []string{"anna"}, storeError: dbError, want: dbError, calls: []string{"access", "lookup", "store"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.cancelAt == "before" {
				cancel()
			}
			var calls []string
			repo := fakeConversationRepository{getGroupByIDForUser: func(context.Context, int64, int64) (*conversation.Group, error) {
				calls = append(calls, "access")
				if tt.cancelAt == "access" {
					cancel()
				}
				if tt.accessError != nil {
					return nil, fmt.Errorf("access: %w", tt.accessError)
				}
				return &conversation.Group{OwnerUserID: tt.owner}, nil
			}}
			users := fakeConversationUsers{getIDsByUsernames: func(context.Context, []string) ([]int64, error) {
				calls = append(calls, "lookup")
				if tt.cancelAt == "lookup" {
					cancel()
				}
				if tt.lookupError != nil {
					return nil, fmt.Errorf("lookup: %w", tt.lookupError)
				}
				return []int64{20}, nil
			}}
			store := fakeConversationGroupStore{createInvitations: func(context.Context, int64, int64, []int64, time.Time) error {
				calls = append(calls, "store")
				return fmt.Errorf("store: %w", tt.storeError)
			}}
			var subscriptions events.Subscriptions
			signals, _ := subscriptions.SubscribeList(20, []byte("session-hash"))
			err := service.NewConversationService(users, repo, nil, nil, store, &subscriptions).CreateInvitations(ctx, tt.id, tt.actor, tt.names)
			if !errors.Is(err, tt.want) || !reflect.DeepEqual(calls, tt.calls) {
				t.Fatalf("error=%v, calls=%v; want %v, %v", err, calls, tt.want, tt.calls)
			}
			select {
			case <-signals:
				t.Fatal("failed invitation sent a list notification")
			default:
			}
		})
	}
}
