package lrucacheghostdagdata

import (
	"sync"
	"testing"
)

// TestConcurrentGetKeepsTheListIntact runs Gets from several goroutines at once and then walks the
// list. Get promotes the entry it finds, which rewrites the list's links; under a read lock two Gets
// rewrote them at the same time, losing entries from the list or linking them into a cycle, so the
// next eviction removed an entry that had just been used - such as virtual's, whose next read then
// went to the database.
func TestConcurrentGetKeepsTheListIntact(t *testing.T) {
	const entries = 64
	cache := New(entries, false)
	for i := range entries {
		cache.Add(newTestHash(t, byte(i)), false, newTestGHOSTDAGData(t, uint64(i)))
	}

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 20000 {
				hash := newTestHash(t, byte((i*7+g*13)%entries))
				if _, ok := cache.Get(hash, false); !ok {
					t.Errorf("entry %s is missing", hash)
					return
				}
			}
		}()
	}
	wg.Wait()

	seen := 0
	var previous *entry
	for e := cache.head; e != nil; e = e.next {
		if e.prev != previous {
			t.Fatalf("entry %d's prev link does not point at the entry before it", seen)
		}
		previous = e
		seen++
		if seen > entries {
			t.Fatalf("the list holds more than the %d entries the cache has: it loops", entries)
		}
	}
	if seen != entries || cache.Len() != entries || cache.tail != previous {
		t.Fatalf("list walk found %d entries, length %d, tail at end %t; want %d", seen, cache.Len(),
			cache.tail == previous, entries)
	}
}
