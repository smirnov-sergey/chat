package events

import "sync"

// Subscriptions хранит активные подписки на события переписок в памяти.
// Нулевое значение готово к использованию.
type Subscriptions struct {
	mu             sync.Mutex
	byConversation map[int64]map[chan struct{}]struct{}
}

// Subscribe возвращает канал сигналов и функцию отписки.
func (s *Subscriptions) Subscribe(conversationID int64) (<-chan struct{}, func()) {
	signals := make(chan struct{}, 1)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.byConversation == nil {
		s.byConversation = make(map[int64]map[chan struct{}]struct{})
	}

	subscribers := s.byConversation[conversationID]
	if subscribers == nil {
		subscribers = make(map[chan struct{}]struct{})
		s.byConversation[conversationID] = subscribers
	}
	subscribers[signals] = struct{}{}

	return signals, func() {
		s.mu.Lock()
		defer s.mu.Unlock()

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
