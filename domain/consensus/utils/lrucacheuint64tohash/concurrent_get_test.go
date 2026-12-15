package lrucacheuint64tohash

import (
	"sync"
	"testing"
)

// TestConcurrentGetKeepsTheListIntact runs Gets from several goroutines at once and then walks the
// list. Get promotes the entry it finds, which rewrites the list's links, so it must hold the lock
// exclusively.
func TestConcurrentGetKeepsTheListIntact(t *testing.T) {
	const entries = 64
	cache := New(entries, false)
	for i := range entries {
		cache.Add(uint64(i), newTestHash(t, byte(i)))
	}

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 20000 {
				key := uint64((i*7 + g*13) % entries)
				if _, ok := cache.Get(key); !ok {
					t.Errorf("entry %d is missing", key)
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

// TestEvictsTheLeastRecentlyUsedEntry pins the eviction order. Adding a new entry used to drop every
// other entry from the list, so a full cache evicted the entry it had just added.
func TestEvictsTheLeastRecentlyUsedEntry(t *testing.T) {
	cache := New(3, false)
	cache.Add(1, newTestHash(t, 1))
	cache.Add(2, newTestHash(t, 2))
	cache.Add(3, newTestHash(t, 3))
	if _, ok := cache.Get(1); !ok {
		t.Fatalf("entry 1 is missing")
	}
	cache.Add(4, newTestHash(t, 4))
	for key, want := range map[uint64]bool{1: true, 2: false, 3: true, 4: true} {
		if cache.Has(key) != want {
			t.Fatalf("after adding 4 to a full cache in which 2 was least recently used, Has(%d) = %t",
				key, !want)
		}
	}
}
