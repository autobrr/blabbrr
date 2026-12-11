package previews

import "container/list"

type lru[K comparable, V any] struct {
	order  *list.List
	items  map[K]*list.Element
	limit  int
	weight int
	weigh  func(V) int
}

type slot[K comparable, V any] struct {
	key    K
	value  V
	weight int
}

func newLRU[K comparable, V any](limit int, weigh func(V) int) *lru[K, V] {
	return &lru[K, V]{order: list.New(), items: make(map[K]*list.Element), limit: limit, weigh: weigh}
}

func (l *lru[K, V]) get(key K) (V, bool) {
	element, ok := l.items[key]
	if !ok {
		var zero V
		return zero, false
	}
	l.order.MoveToFront(element)
	return element.Value.(*slot[K, V]).value, true
}

func (l *lru[K, V]) put(key K, value V) {
	l.drop(key)
	weight := l.weigh(value)
	if weight > l.limit {
		return
	}
	l.items[key] = l.order.PushFront(&slot[K, V]{key: key, value: value, weight: weight})
	l.weight += weight
	for l.weight > l.limit {
		l.drop(l.order.Back().Value.(*slot[K, V]).key)
	}
}

func (l *lru[K, V]) drop(key K) {
	element, ok := l.items[key]
	if !ok {
		return
	}
	l.order.Remove(element)
	delete(l.items, key)
	l.weight -= element.Value.(*slot[K, V]).weight
}

func one[V any](V) int { return 1 }
