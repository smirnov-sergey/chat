package events_test

import (
	"sync"
	"testing"
	"time"

	"chat/internal/events"
)

func TestSubscriptionsNotify(t *testing.T) {
	var subscriptions events.Subscriptions
	first, _ := subscriptions.Subscribe(7, 42, []byte("first-session-hash"))
	second, _ := subscriptions.Subscribe(7, 43, []byte("second-session-hash"))
	unrelatedConversation, _ := subscriptions.Subscribe(42, 42, []byte("first-session-hash"))
	firstList, _ := subscriptions.SubscribeList(42, []byte("first-session-hash"))
	otherSessionList, _ := subscriptions.SubscribeList(42, []byte("other-session-hash"))
	secondList, _ := subscriptions.SubscribeList(43, []byte("second-session-hash"))
	unrelatedList, _ := subscriptions.SubscribeList(7, []byte("unrelated-session-hash"))

	notified := make(chan struct{})
	go func() {
		subscriptions.Notify(7)
		subscriptions.Notify(7)
		subscriptions.NotifyLists([]int64{42, 43})
		subscriptions.NotifyLists([]int64{42, 43})
		close(notified)
	}()
	select {
	case <-notified:
	case <-time.After(time.Second):
		t.Fatal("a full signal channel blocked notification")
	}

	for _, signals := range []<-chan struct{}{first, second, firstList, otherSessionList, secondList} {
		select {
		case _, open := <-signals:
			if !open {
				t.Fatal("active subscription was closed")
			}
		default:
			t.Fatal("subscriber did not receive a signal")
		}
		select {
		case <-signals:
			t.Fatal("pending notifications must be combined into one signal")
		default:
		}
	}
	for _, signals := range []<-chan struct{}{unrelatedConversation, unrelatedList} {
		select {
		case <-signals:
			t.Fatal("an unrelated subscription received a signal")
		default:
		}
	}
}

func TestSubscriptionsNotifyMessageDeletions(t *testing.T) {
	var subscriptions events.Subscriptions
	first, _ := subscriptions.SubscribeMessageDeletions(7, 42, []byte("first"))
	second, _ := subscriptions.SubscribeMessageDeletions(7, 42, []byte("second"))
	peer, _ := subscriptions.SubscribeMessageDeletions(7, 43, []byte("peer"))
	other, _ := subscriptions.SubscribeMessageDeletions(8, 42, []byte("first"))
	messages, _ := subscriptions.Subscribe(7, 42, []byte("first"))

	subscriptions.NotifyMessageDeletions(7, []int64{42})
	subscriptions.NotifyMessageDeletions(7, []int64{42})
	if len(first) != 1 || len(second) != 1 || len(peer) != 0 || len(other) != 0 || len(messages) != 0 {
		t.Fatal("deletion signals must be scoped to the conversation and affected users and combined when pending")
	}
	subscriptions.Revoke(7, 42)
	for _, signals := range []<-chan struct{}{first, second} {
		select {
		case _, open := <-signals:
			if open {
				t.Fatal("pending deletion signal survived revocation")
			}
		default:
			t.Fatal("revocation must close deletion subscriptions")
		}
	}
	subscriptions.NotifyMessageDeletions(7, []int64{42, 43})
	if len(peer) != 1 || len(other) != 0 {
		t.Fatal("revocation affected an unrelated deletion subscription")
	}
	subscriptions.RevokeSession([]byte("peer"))
	select {
	case _, open := <-peer:
		if open {
			t.Fatal("pending deletion signal survived session revocation")
		}
	default:
		t.Fatal("session revocation must close deletion subscriptions")
	}
}

func TestSubscriptionsNotifyMessageEdits(t *testing.T) {
	var subscriptions events.Subscriptions
	first, _ := subscriptions.SubscribeMessageEdits(7, 42, []byte("first"))
	second, _ := subscriptions.SubscribeMessageEdits(7, 42, []byte("second"))
	peer, _ := subscriptions.SubscribeMessageEdits(7, 43, []byte("peer"))
	outsider, _ := subscriptions.SubscribeMessageEdits(7, 44, []byte("outsider"))
	other, _ := subscriptions.SubscribeMessageEdits(8, 42, []byte("first"))
	messages, _ := subscriptions.Subscribe(7, 42, []byte("first"))
	deletions, _ := subscriptions.SubscribeMessageDeletions(7, 42, []byte("first"))

	subscriptions.NotifyMessageEdits(7, []int64{42, 43})
	subscriptions.NotifyMessageEdits(7, []int64{42, 43})
	if len(first) != 1 || len(second) != 1 || len(peer) != 1 || len(outsider) != 0 || len(other) != 0 || len(messages) != 0 || len(deletions) != 0 {
		t.Fatal("edit signals must be scoped to current participants and combined when pending")
	}
	subscriptions.Revoke(7, 42)
	for _, signals := range []<-chan struct{}{first, second} {
		select {
		case _, open := <-signals:
			if open {
				t.Fatal("pending edit signal survived revocation")
			}
		default:
			t.Fatal("revocation must close edit subscriptions")
		}
	}
	subscriptions.NotifyMessageEdits(8, []int64{42})
	if len(other) != 1 {
		t.Fatal("revocation affected another conversation")
	}
	subscriptions.RevokeSession([]byte("peer"))
	select {
	case _, open := <-peer:
		if open {
			t.Fatal("pending edit signal survived session revocation")
		}
	default:
		t.Fatal("session revocation must close edit subscriptions")
	}
}

func TestSubscriptionsUnsubscribe(t *testing.T) {
	var subscriptions events.Subscriptions
	tokenHash := []byte("session-hash")
	signals, unsubscribe := subscriptions.Subscribe(7, 42, tokenHash)
	subscriptions.Notify(7)
	remaining, _ := subscriptions.Subscribe(7, 42, tokenHash)
	unsubscribe()
	unsubscribe()

	select {
	case _, open := <-signals:
		if open {
			t.Fatal("a pending signal survived unsubscribe")
		}
	default:
		t.Fatal("unsubscribe did not close the channel")
	}
	subscriptions.Notify(7)
	select {
	case _, open := <-remaining:
		if !open {
			t.Fatal("another subscription was closed")
		}
	default:
		t.Fatal("another subscription did not receive a signal")
	}
}

func TestSubscriptionsRevoke(t *testing.T) {
	var subscriptions events.Subscriptions
	first, unsubscribe := subscriptions.Subscribe(7, 42, []byte("first-session-hash"))
	second, _ := subscriptions.Subscribe(7, 42, []byte("second-session-hash"))
	subscriptions.Notify(7)
	otherUser, _ := subscriptions.Subscribe(7, 43, []byte("other-user-session-hash"))
	otherConversation, _ := subscriptions.Subscribe(8, 42, []byte("first-session-hash"))
	list, _ := subscriptions.SubscribeList(42, []byte("first-session-hash"))

	subscriptions.Revoke(7, 42)
	unsubscribe()
	for _, signals := range []<-chan struct{}{first, second} {
		select {
		case _, open := <-signals:
			if open {
				t.Fatal("a pending signal survived revocation")
			}
		default:
			t.Fatal("revocation did not close a subscription")
		}
	}

	subscriptions.Notify(7)
	subscriptions.Notify(8)
	subscriptions.NotifyLists([]int64{42})
	for _, signals := range []<-chan struct{}{otherUser, otherConversation, list} {
		select {
		case _, open := <-signals:
			if !open {
				t.Fatal("revocation closed an unrelated subscription")
			}
		default:
			t.Fatal("an unrelated subscription did not receive a signal")
		}
	}
}

func TestSubscriptionsRevokeSession(t *testing.T) {
	var subscriptions events.Subscriptions
	tokenHash := []byte("first-session-hash")
	first, unsubscribe := subscriptions.Subscribe(7, 42, tokenHash)
	second, _ := subscriptions.Subscribe(7, 42, tokenHash)
	otherConversation, _ := subscriptions.Subscribe(8, 42, tokenHash)
	list, unsubscribeList := subscriptions.SubscribeList(42, tokenHash)
	subscriptions.Notify(7)
	subscriptions.Notify(8)
	subscriptions.NotifyLists([]int64{42})
	otherSession, _ := subscriptions.Subscribe(7, 42, []byte("second-session-hash"))
	otherSessionList, _ := subscriptions.SubscribeList(42, []byte("second-session-hash"))

	subscriptions.RevokeSession([]byte("first-session-hash"))
	for _, signals := range []<-chan struct{}{first, second, otherConversation, list} {
		select {
		case _, open := <-signals:
			if open {
				t.Fatal("a pending signal survived session revocation")
			}
		default:
			t.Fatal("session revocation did not close a subscription")
		}
	}
	unsubscribe()
	unsubscribeList()

	subscriptions.Notify(7)
	subscriptions.NotifyLists([]int64{42})
	for _, signals := range []<-chan struct{}{otherSession, otherSessionList} {
		select {
		case _, open := <-signals:
			if !open {
				t.Fatal("session revocation closed the other session's subscription")
			}
		default:
			t.Fatal("the other session did not receive a signal")
		}
	}
}

func TestSubscriptionsConcurrentNotifyAndRevoke(t *testing.T) {
	var subscriptions events.Subscriptions
	tokenHash := []byte("session-hash")
	start := make(chan struct{})
	var operations sync.WaitGroup
	operations.Go(func() {
		<-start
		for range 100 {
			subscriptions.Notify(7)
			subscriptions.NotifyLists([]int64{42})
			subscriptions.NotifyMessageEdits(7, []int64{42})
		}
	})
	operations.Go(func() {
		<-start
		for range 100 {
			_, unsubscribe := subscriptions.Subscribe(7, 42, tokenHash)
			_, unsubscribeList := subscriptions.SubscribeList(42, tokenHash)
			_, unsubscribeEdits := subscriptions.SubscribeMessageEdits(7, 42, tokenHash)
			unsubscribe()
			unsubscribeList()
			unsubscribeEdits()
		}
	})
	operations.Go(func() {
		<-start
		for range 100 {
			subscriptions.Revoke(7, 42)
			subscriptions.RevokeSession(tokenHash)
		}
	})
	close(start)
	operations.Wait()
}
