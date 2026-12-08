package events_test

import (
	"sync"
	"testing"
	"time"

	"chat/internal/events"
)

func TestSubscriptionsNotify(t *testing.T) {
	var subscriptions events.Subscriptions
	first, _ := subscriptions.Subscribe(7, 42)
	second, _ := subscriptions.Subscribe(7, 43)
	unrelated, _ := subscriptions.Subscribe(8, 42)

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
	signals, unsubscribe := subscriptions.Subscribe(7, 42)
	subscriptions.Notify(7)
	remaining, _ := subscriptions.Subscribe(7, 42)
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
	first, unsubscribe := subscriptions.Subscribe(7, 42)
	second, _ := subscriptions.Subscribe(7, 42)
	subscriptions.Notify(7)
	otherUser, _ := subscriptions.Subscribe(7, 43)
	otherConversation, _ := subscriptions.Subscribe(8, 42)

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

func TestSubscriptionsConcurrentNotifyAndRevoke(t *testing.T) {
	var subscriptions events.Subscriptions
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
			_, unsubscribe := subscriptions.Subscribe(7, 42)
			unsubscribe()
		}
	})
	operations.Go(func() {
		<-start
		for range 100 {
			subscriptions.Revoke(7, 42)
		}
	})
	close(start)
	operations.Wait()
}
