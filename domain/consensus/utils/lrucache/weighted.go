package lrucache

import (
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
)

// ConcurrentWeighted is a ConcurrentLRUCache bounded by a weight budget as well as by entry count,
// for decoded values whose size varies by orders of magnitude, so that a count alone bounds nothing.
// The caller weighs each value when it adds it, and the weight is kept with the entry: the cache
// never weighs a value again, so a value may become unreadable while cached (an invalidated
// UTXODiff panics on read) without breaking eviction.
type ConcurrentWeighted[V any] struct {
	mu       sync.Mutex
	lru      *LRUCache[weightedEntry[V]]
	capacity int
	budget   int
	weight   int
}

type weightedEntry[V any] struct {
	value  V
	weight int
}

// NewConcurrentWeighted creates a cache of at most capacity entries weighing at most budget.
func NewConcurrentWeighted[V any](capacity, budget int, preallocate bool) *ConcurrentWeighted[V] {
	return &ConcurrentWeighted[V]{
		lru:      New[weightedEntry[V]](capacity, preallocate),
		capacity: capacity,
		budget:   budget,
	}
}

// Add caches value under key with the given weight, evicting least recently used entries until both
// the count and the weight budget hold. A value heavier than the whole budget is not cached, and any
// older value under key is dropped either way.
func (c *ConcurrentWeighted[V]) Add(key *externalapi.DomainHash, value V, weight int) {
	c.mu.Lock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "weighted.Add.c.mu.Lock")
	defer _lockTiming1()
	defer c.mu.Unlock()
	c.remove(key)
	if key == nil || weight > c.budget {
		return
	}
	for c.lru.Len() > 0 && (c.weight+weight > c.budget || c.lru.Len() >= c.capacity) {
		_, evicted, _ := c.lru.RemoveOldest()
		c.weight -= evicted.weight
	}
	c.lru.Add(key, weightedEntry[V]{value: value, weight: weight})
	c.weight += weight
}

// Get returns the value cached under key and promotes it to most recently used.
func (c *ConcurrentWeighted[V]) Get(key *externalapi.DomainHash) (V, bool) {
	c.mu.Lock()
	_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "weighted.Get.c.mu.Lock")
	defer _lockTiming2()
	defer c.mu.Unlock()
	entry, ok := c.lru.Get(key)
	return entry.value, ok
}

// Has reports whether key is cached, without changing LRU order.
func (c *ConcurrentWeighted[V]) Has(key *externalapi.DomainHash) bool {
	c.mu.Lock()
	_lockTiming3 := logger.LogAndMeasureExecutionTime(log, "weighted.Has.c.mu.Lock")
	defer _lockTiming3()
	defer c.mu.Unlock()
	return c.lru.Has(key)
}

// Remove drops key from the cache, if it is there.
func (c *ConcurrentWeighted[V]) Remove(key *externalapi.DomainHash) {
	c.mu.Lock()
	_lockTiming4 := logger.LogAndMeasureExecutionTime(log, "weighted.Remove.c.mu.Lock")
	defer _lockTiming4()
	defer c.mu.Unlock()
	c.remove(key)
}

// Clear empties the cache.
func (c *ConcurrentWeighted[V]) Clear() {
	c.mu.Lock()
	_lockTiming5 := logger.LogAndMeasureExecutionTime(log, "weighted.Clear.c.mu.Lock")
	defer _lockTiming5()
	defer c.mu.Unlock()
	c.lru.Clear()
	c.weight = 0
}

// Len returns the number of cached entries.
func (c *ConcurrentWeighted[V]) Len() int {
	c.mu.Lock()
	_lockTiming6 := logger.LogAndMeasureExecutionTime(log, "weighted.Len.c.mu.Lock")
	defer _lockTiming6()
	defer c.mu.Unlock()
	return c.lru.Len()
}

// Weight returns the total weight of the cached entries.
func (c *ConcurrentWeighted[V]) Weight() int {
	c.mu.Lock()
	_lockTiming7 := logger.LogAndMeasureExecutionTime(log, "weighted.Weight.c.mu.Lock")
	defer _lockTiming7()
	defer c.mu.Unlock()
	return c.weight
}

func (c *ConcurrentWeighted[V]) remove(key *externalapi.DomainHash) {
	if entry, ok := c.lru.Peek(key); ok {
		c.lru.Remove(key)
		c.weight -= entry.weight
	}
}
