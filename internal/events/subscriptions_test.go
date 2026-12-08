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
	unrelated, _ := subscriptions.Subscribe(8, 42, []byte("first-session-hash"))

	notified := make(chan struct{})
	go func() {
		subscriptions.Notify(7)
		subscriptions.Notify(7)
		close(notified)
	}()
	select {
	case <-notified:
	case <-time.After(time.Second):
		t.Fatal("a full signal channel blocked notification")
	}

	for _, signals := range []<-chan struct{}{first, second} {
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
	select {
	case <-unrelated:
		t.Fatal("subscriber received a signal for a different conversation")
	default:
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
	for _, signals := range []<-chan struct{}{otherUser, otherConversation} {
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
	subscriptions.Notify(7)
	subscriptions.Notify(8)
	otherSession, _ := subscriptions.Subscribe(7, 42, []byte("second-session-hash"))

	subscriptions.RevokeSession([]byte("first-session-hash"))
	unsubscribe()
	for _, signals := range []<-chan struct{}{first, second, otherConversation} {
		select {
		case _, open := <-signals:
			if open {
				t.Fatal("a pending signal survived session revocation")
			}
		default:
			t.Fatal("session revocation did not close a subscription")
		}
	}

	subscriptions.Notify(7)
	select {
	case _, open := <-otherSession:
		if !open {
			t.Fatal("session revocation closed the other session's subscription")
		}
	default:
		t.Fatal("the other session did not receive a signal")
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
		}
	})
	operations.Go(func() {
		<-start
		for range 100 {
			_, unsubscribe := subscriptions.Subscribe(7, 42, tokenHash)
			unsubscribe()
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
