package ratelimit

import (
	"container/list"
	"context"
	"sync"
	"time"
)

// memory counts in this process. It holds at most capacity counters, and the
// one whose last accepted request is the oldest makes room for a new one.
type memory struct {
	capacity int
	// now is time.Now outside tests.
	now func() time.Time

	mu       sync.Mutex
	counters map[string]*list.Element
	// order has one *entry for each counter, the last to accept at the front.
	order *list.List
}

type entry struct {
	key string
	// accepted are the times of the requests in the window, the oldest first.
	accepted []time.Time
}

func newMemory(capacity int) *memory {
	return &memory{capacity: capacity, now: time.Now, counters: map[string]*list.Element{}, order: list.New()}
}

func (m *memory) take(_ context.Context, key string, rule Rule) (time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Read under the lock, so that the times of a counter are in order.
	now := m.now()

	element, found := m.counters[key]
	if !found {
		if m.order.Len() >= m.capacity {
			oldest, _ := m.order.Remove(m.order.Back()).(*entry)
			delete(m.counters, oldest.key)
		}
		element = m.order.PushFront(&entry{key: key})
		m.counters[key] = element
	}
	e, _ := element.Value.(*entry)
	for len(e.accepted) > 0 && now.Sub(e.accepted[0]) >= rule.Window {
		e.accepted = e.accepted[1:]
	}
	if n := len(e.accepted); n >= rule.Limit {
		return e.accepted[n-rule.Limit].Add(rule.Window).Sub(now), nil
	}
	e.accepted = append(e.accepted, now)
	m.order.MoveToFront(element)
	return 0, nil
}
