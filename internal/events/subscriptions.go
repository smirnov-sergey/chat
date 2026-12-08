package events

import "sync"

// Subscriptions хранит активные подписки на события переписок в памяти.
// Нулевое значение готово к использованию.
type Subscriptions struct {
	mu             sync.Mutex
	byConversation map[int64]map[chan struct{}]int64
}

// Subscribe возвращает канал сигналов и функцию отписки.
func (s *Subscriptions) Subscribe(conversationID, userID int64) (<-chan struct{}, func()) {
	signals := make(chan struct{}, 1)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.byConversation == nil {
		s.byConversation = make(map[int64]map[chan struct{}]int64)
	}

	subscribers := s.byConversation[conversationID]
	if subscribers == nil {
		subscribers = make(map[chan struct{}]int64)
		s.byConversation[conversationID] = subscribers
	}
	subscribers[signals] = userID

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

	for signals, subscriberID := range s.byConversation[conversationID] {
		if subscriberID == userID {
			s.unsubscribeLocked(conversationID, signals)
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
