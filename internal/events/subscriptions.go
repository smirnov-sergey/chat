package events

import "sync"

type subscription struct {
	userID    int64
	tokenHash string
}

// Subscriptions хранит активные подписки на события переписок в памяти.
// Нулевое значение готово к использованию.
type Subscriptions struct {
	mu             sync.Mutex
	byConversation map[int64]map[chan struct{}]subscription
}

// Subscribe возвращает канал сигналов и функцию отписки.
func (s *Subscriptions) Subscribe(conversationID, userID int64, tokenHash []byte) (<-chan struct{}, func()) {
	signals := make(chan struct{}, 1)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.byConversation == nil {
		s.byConversation = make(map[int64]map[chan struct{}]subscription)
	}

	subscribers := s.byConversation[conversationID]
	if subscribers == nil {
		subscribers = make(map[chan struct{}]subscription)
		s.byConversation[conversationID] = subscribers
	}
	subscribers[signals] = subscription{userID: userID, tokenHash: string(tokenHash)}

	return signals, func() {
		s.mu.Lock()
		defer s.mu.Unlock()

		s.unsubscribeLocked(conversationID, signals)
	}
}

// Notify отправляет сигнал подписчикам переписки без ожидания чтения.
func (s *Subscriptions) Notify(conversationID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for signals := range s.byConversation[conversationID] {
		select {
		case signals <- struct{}{}:
		default:
			// В канале уже есть сигнал о новых сообщениях.
		}
	}
}

// Revoke закрывает все подписки пользователя на указанную переписку.
func (s *Subscriptions) Revoke(conversationID, userID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for signals, subscriber := range s.byConversation[conversationID] {
		if subscriber.userID == userID {
			s.unsubscribeLocked(conversationID, signals)
		}
	}
}

// RevokeSession закрывает подписки сессии во всех переписках.
func (s *Subscriptions) RevokeSession(tokenHash []byte) {
	hash := string(tokenHash)
	s.mu.Lock()
	defer s.mu.Unlock()

	for conversationID, subscribers := range s.byConversation {
		for signals, subscriber := range subscribers {
			if subscriber.tokenHash == hash {
				s.unsubscribeLocked(conversationID, signals)
			}
		}
	}
}

// unsubscribeLocked вызывается под блокировкой s.mu.
func (s *Subscriptions) unsubscribeLocked(conversationID int64, signals chan struct{}) {
	subscribers := s.byConversation[conversationID]
	if _, exists := subscribers[signals]; !exists {
		return
	}

	delete(subscribers, signals)
	if len(subscribers) == 0 {
		delete(s.byConversation, conversationID)
	}

	// Убираем ожидающий сигнал перед закрытием канала.
	select {
	case <-signals:
	default:
	}

	close(signals)
}
