package lrucacheuint64tohash

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// entry holds the value + intrusive doubly-linked list pointers
type entry struct {
	key   uint64
	value *externalapi.DomainHash

	prev *entry
	next *entry
}

// LRUCache is an intrusive doubly-linked list based LRU cache.
// Not safe for concurrent use without external synchronization.
type LRUCache struct {
	// mu       sync.RWMutex
	cache    map[uint64]*entry
	head     *entry // most recently used
	tail     *entry // least recently used
	capacity int
	length   int // explicit count for O(1) Len()
}

// New creates a new LRU cache
func New(capacity int, preallocate bool) *LRUCache {
	m := make(map[uint64]*entry)
	if preallocate {
		m = make(map[uint64]*entry, capacity+(capacity>>2)) // ~25% headroom
	}
	return &LRUCache{
		cache:    m,
		capacity: capacity,
	}
}

// moveToFront promotes the entry to MRU (head) position
func (c *LRUCache) moveToFront(e *entry) {
	if e == c.head {
		return
	}

	// Unlink. A new entry from Add is not in the list yet: its nil links must not be read as "first"
	// and "last", which reset head and tail and dropped every other entry from the list, after which
	// eviction removed the entry just added instead of the least recently used one.
	if e.prev != nil {
		e.prev.next = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	}
	if e == c.tail {
		c.tail = e.prev
	}

	// link to front
	e.prev = nil
	e.next = c.head
	if c.head != nil {
		c.head.prev = e
	}
	c.head = e

	// first item case
	if c.tail == nil {
		c.tail = e
	}
}

// Add inserts or updates the value and promotes to front
func (c *LRUCache) Add(key uint64, value *externalapi.DomainHash) {
	// c.mu.Lock()
	// defer c.mu.Unlock()
	if e, ok := c.cache[key]; ok {
		e.value = value
		c.moveToFront(e)
		return
	}

	e := &entry{
		key:   key,
		value: value,
	}

	c.moveToFront(e)
	c.cache[key] = e
	c.length++

	if c.length > c.capacity {
		c.evict()
	}
}

// Get returns the value if present and promotes to MRU
func (c *LRUCache) Get(key uint64) (*externalapi.DomainHash, bool) {
	// c.mu.Lock() // exclusive: promotion mutates the list
	// defer c.mu.Unlock()
	e, ok := c.cache[key]
	if !ok {
		return nil, false
	}

	// kept nil check to match original behavior (though usually redundant)
	if e.value == nil {
		return nil, false
	}

	c.moveToFront(e)
	return e.value, true
}

// Has checks existence without promotion
func (c *LRUCache) Has(key uint64) bool {
	// c.mu.RLock()
	// defer c.mu.RUnlock()
	e, ok := c.cache[key]
	return ok && e.value != nil
}

// Remove deletes the entry if it exists
func (c *LRUCache) Remove(key uint64) {
	// c.mu.Lock()
	// defer c.mu.Unlock()
	e, ok := c.cache[key]
	if !ok {
		return
	}

	c.unlink(e)
	delete(c.cache, key)
	c.length--
}

// evict removes the least recently used entry (tail)
func (c *LRUCache) evict() {
	if c.tail == nil {
		return
	}

	e := c.tail
	c.unlink(e)
	delete(c.cache, e.key)
	c.length--
}

// unlink removes node from the list (does not delete from map)
func (c *LRUCache) unlink(e *entry) {
	if e.prev != nil {
		e.prev.next = e.next
	} else {
		c.head = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	} else {
		c.tail = e.prev
	}

	// help GC a tiny bit
	e.prev = nil
	e.next = nil
}

// Clear empties the cache
func (c *LRUCache) Clear() {
	// c.mu.Lock()
	// defer c.mu.Unlock()
	c.cache = make(map[uint64]*entry, c.capacity>>1)
	c.head = nil
	c.tail = nil
	c.length = 0
}

// Len returns current number of items
func (c *LRUCache) Len() int {
	// c.mu.RLock()
	// defer c.mu.RUnlock()
	return c.length
}
