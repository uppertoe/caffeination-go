package stats

import "sync"

// memo keeps the last few results of a costly computation, by key, as the
// Python app's lru_cache and _PANELS did: the oldest entry goes first.
type memo[T any] struct {
	mu   sync.Mutex
	keep int
	keys []string
	vals map[string]T
}

func newMemo[T any](keep int) *memo[T] {
	return &memo[T]{keep: keep, vals: map[string]T{}}
}

func (m *memo[T]) get(key string, compute func() T) T {
	m.mu.Lock()
	v, ok := m.vals[key]
	m.mu.Unlock()
	if ok {
		return v
	}
	v = compute()
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.vals[key]; !ok {
		if len(m.keys) >= m.keep {
			delete(m.vals, m.keys[0])
			m.keys = m.keys[1:]
		}
		m.keys = append(m.keys, key)
		m.vals[key] = v
	}
	return m.vals[key]
}
