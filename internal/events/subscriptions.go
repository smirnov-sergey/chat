package events

import (
	"slices"
	"sync"
)

type subscription struct {
	userID    int64
	tokenHash string
}

type subscriptionKind string

const (
	conversation    subscriptionKind = "conversation"
	user            subscriptionKind = "user"
	messageDeletion subscriptionKind = "message_deletion"
)

type subscriptionTopic struct {
	kind subscriptionKind
	id   int64
}

// Subscriptions хранит подписки на отдельные переписки и списки переписок.
// Нулевое значение готово к использованию.
type Subscriptions struct {
	mu      sync.Mutex
	byTopic map[subscriptionTopic]map[chan struct{}]subscription
}

// Subscribe регистрирует подписку на отдельную переписку.
func (s *Subscriptions) Subscribe(conversationID, userID int64, tokenHash []byte) (<-chan struct{}, func()) {
	return s.subscribe(subscriptionTopic{kind: conversation, id: conversationID}, userID, tokenHash)
}

// SubscribeList регистрирует подписку на список переписок пользователя.
func (s *Subscriptions) SubscribeList(userID int64, tokenHash []byte) (<-chan struct{}, func()) {
	return s.subscribe(subscriptionTopic{kind: user, id: userID}, userID, tokenHash)
}

// SubscribeMessageDeletions регистрирует подписку на удаление сообщений в переписке.
func (s *Subscriptions) SubscribeMessageDeletions(conversationID, userID int64, tokenHash []byte) (<-chan struct{}, func()) {
	return s.subscribe(subscriptionTopic{kind: messageDeletion, id: conversationID}, userID, tokenHash)
}

// Notify отправляет сигнал подписчикам переписки без ожидания чтения.
func (s *Subscriptions) Notify(conversationID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.notifyLocked(subscriptionTopic{kind: conversation, id: conversationID})
}

// NotifyLists отправляет сигнал подписчикам списков указанных пользователей.
func (s *Subscriptions) NotifyLists(userIDs []int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, userID := range userIDs {
		s.notifyLocked(subscriptionTopic{kind: user, id: userID})
	}
}

// NotifyMessageDeletions отправляет сигнал только пользователям, для которых удалено сообщение.
func (s *Subscriptions) NotifyMessageDeletions(conversationID int64, userIDs []int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for signals, subscriber := range s.byTopic[subscriptionTopic{kind: messageDeletion, id: conversationID}] {
		if slices.Contains(userIDs, subscriber.userID) {
			select {
			case signals <- struct{}{}:
			default:
			}
		}
	}
}

// Revoke закрывает все подписки пользователя на указанную переписку.
func (s *Subscriptions) Revoke(conversationID, userID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, kind := range []subscriptionKind{conversation, messageDeletion} {
		topic := subscriptionTopic{kind: kind, id: conversationID}
		for signals, subscriber := range s.byTopic[topic] {
			if subscriber.userID == userID {
				s.unsubscribeLocked(topic, signals)
			}
		}
	}
}

// RevokeSession закрывает все подписки сессии.
func (s *Subscriptions) RevokeSession(tokenHash []byte) {
	hash := string(tokenHash)
	s.mu.Lock()
	defer s.mu.Unlock()

	for topic, subscribers := range s.byTopic {
		for signals, subscriber := range subscribers {
			if subscriber.tokenHash == hash {
				s.unsubscribeLocked(topic, signals)
			}
		}
	}
}

func (s *Subscriptions) subscribe(topic subscriptionTopic, userID int64, tokenHash []byte) (<-chan struct{}, func()) {
	signals := make(chan struct{}, 1)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.byTopic == nil {
		s.byTopic = make(map[subscriptionTopic]map[chan struct{}]subscription)
	}

	subscribers := s.byTopic[topic]
	if subscribers == nil {
		subscribers = make(map[chan struct{}]subscription)
		s.byTopic[topic] = subscribers
	}
	subscribers[signals] = subscription{userID: userID, tokenHash: string(tokenHash)}

	return signals, func() {
		s.mu.Lock()
		defer s.mu.Unlock()

		s.unsubscribeLocked(topic, signals)
	}
}

// notifyLocked вызывается под блокировкой s.mu.
func (s *Subscriptions) notifyLocked(topic subscriptionTopic) {
	for signals := range s.byTopic[topic] {
		select {
		case signals <- struct{}{}:
		default:
			// В канале уже есть ожидающий сигнал.
		}
	}
}

// unsubscribeLocked вызывается под блокировкой s.mu.
func (s *Subscriptions) unsubscribeLocked(topic subscriptionTopic, signals chan struct{}) {
	subscribers := s.byTopic[topic]
	if _, exists := subscribers[signals]; !exists {
		return
	}

	delete(subscribers, signals)
	if len(subscribers) == 0 {
		delete(s.byTopic, topic)
	}

	// Убираем ожидающий сигнал перед закрытием канала.
	select {
	case <-signals:
	default:
	}

	close(signals)
}
