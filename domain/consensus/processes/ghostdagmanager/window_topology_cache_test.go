package ghostdagmanager

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

func testCacheHash(b byte) *externalapi.DomainHash {
	var bytes [externalapi.DomainHashSize]byte
	bytes[0] = b
	return externalapi.NewDomainHashFromByteArray(&bytes)
}

// TestWindowTopologyCacheBounded pins that the cache never holds more than its capacity and evicts the
// oldest entry first. Header validation fills it without a virtual resolution to clear it, so an
// unbounded cache grew with every header of an IBD.
func TestWindowTopologyCacheBounded(t *testing.T) {
	g := testCacheHash(0)
	key := func(i byte) windowTopologyCacheKey {
		return newWindowTopologyCacheKey([]*externalapi.DomainHash{testCacheHash(i), testCacheHash(i + 100)}, g)
	}
	cache := newWindowTopologyCache(3)
	topologies := make([]*windowTopology, 5)
	for i := range topologies {
		topologies[i] = &windowTopology{}
		cache.put(key(byte(i+1)), topologies[i])
		if cache.len() > 3 {
			t.Fatalf("cache holds %d entries after %d puts, capacity 3", cache.len(), i+1)
		}
	}
	for i := range topologies {
		got, ok := cache.get(key(byte(i + 1)))
		if wantPresent := i >= 2; ok != wantPresent || (ok && got != topologies[i]) {
			t.Fatalf("entry %d: present=%t, want present=%t", i, ok, wantPresent)
		}
	}

	cache.clear()
	if cache.len() != 0 {
		t.Fatalf("cache holds %d entries after clear", cache.len())
	}
	cache.put(key(9), topologies[0])
	if got, ok := cache.get(key(9)); !ok || got != topologies[0] {
		t.Fatalf("cache lost an entry put after clear")
	}
}

// TestWindowTopologyCacheKeyIgnoresOrder pins that the key names the window's block set, not the order
// the window lists it in, and that it depends on g.
func TestWindowTopologyCacheKeyIgnoresOrder(t *testing.T) {
	a, b, c := testCacheHash(1), testCacheHash(2), testCacheHash(3)
	g := testCacheHash(9)
	if newWindowTopologyCacheKey([]*externalapi.DomainHash{a, b, c}, g) !=
		newWindowTopologyCacheKey([]*externalapi.DomainHash{c, a, b}, g) {
		t.Fatalf("key depends on the window's order")
	}
	if newWindowTopologyCacheKey([]*externalapi.DomainHash{a, b, c}, g) ==
		newWindowTopologyCacheKey([]*externalapi.DomainHash{a, b, c}, a) {
		t.Fatalf("key ignores g")
	}
	if newWindowTopologyCacheKey([]*externalapi.DomainHash{a, b}, g) ==
		newWindowTopologyCacheKey([]*externalapi.DomainHash{a, b, c}, g) {
		t.Fatalf("key ignores a block")
	}
}
