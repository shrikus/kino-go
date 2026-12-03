package cache

import (
	"container/list"
	"sync"
)

// lru is the in-memory tier, bounded by the total size of values.
type lru struct {
	mu    sync.Mutex
	max   int64
	size  int64
	ll    *list.List
	items map[string]*list.Element
}

type lruItem struct {
	key string
	e   *entry
}

func newLRU(max int64) *lru {
	return &lru{max: max, ll: list.New(), items: map[string]*list.Element{}}
}

func (l *lru) get(key string) *entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	if el, ok := l.items[key]; ok {
		l.ll.MoveToFront(el)
		return el.Value.(*lruItem).e
	}
	return nil
}

func (l *lru) put(key string, e *entry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if el, ok := l.items[key]; ok {
		l.size -= int64(len(el.Value.(*lruItem).e.data))
		l.ll.Remove(el)
		delete(l.items, key)
	}
	// values larger than 1/64 of the tier stay on disk only
	if int64(len(e.data)) > l.max/64 {
		return
	}
	l.items[key] = l.ll.PushFront(&lruItem{key: key, e: e})
	l.size += int64(len(e.data))
	for l.size > l.max {
		el := l.ll.Back()
		it := el.Value.(*lruItem)
		l.ll.Remove(el)
		delete(l.items, it.key)
		l.size -= int64(len(it.e.data))
	}
}

func (l *lru) remove(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if el, ok := l.items[key]; ok {
		l.size -= int64(len(el.Value.(*lruItem).e.data))
		l.ll.Remove(el)
		delete(l.items, key)
	}
}

func (l *lru) usage() (int64, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.size, len(l.items)
}
