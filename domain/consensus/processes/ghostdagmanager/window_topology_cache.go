package ghostdagmanager

import (
	"crypto/sha256"
	"sort"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// windowTopologyCacheCapacity bounds the rank-window topologies kept between virtual resolutions. A
// topology over a full 100-block window holds about 12 KB, so the cache stays under about 3 MB.
//
// The bound matters because only pickVirtualParents clears the cache, and header validation fills it
// too: every block whose parents conflict ranks them. A headers-first IBD validates hundreds of
// thousands of headers without resolving virtual once, and the unbounded map it replaced kept a
// topology for about every second header - gigabytes before the first resolution.
const windowTopologyCacheCapacity = 256

// windowTopologyCacheKey identifies a rank window: its genesis g and its block set, in any order.
type windowTopologyCacheKey [sha256.Size]byte

// newWindowTopologyCacheKey digests g and the window's blocks sorted by hash. The hex-string key it
// replaces cost about 6.5 KB of allocation per call for a full window, kept alive for as long as the
// entry was.
func newWindowTopologyCacheKey(blocks []*externalapi.DomainHash, g *externalapi.DomainHash) windowTopologyCacheKey {
	sorted := make([]*externalapi.DomainHash, len(blocks))
	copy(sorted, blocks)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Less(sorted[j]) })

	hasher := sha256.New()
	hasher.Write(g.ByteSlice())
	for _, block := range sorted {
		hasher.Write(block.ByteSlice())
	}
	var key windowTopologyCacheKey
	hasher.Sum(key[:0])
	return key
}

// windowTopologyCache is a bounded map of rank-window topologies, evicting the oldest entry first.
// Like the map it replaces it is used under the consensus lock and is not safe for concurrent use.
type windowTopologyCache struct {
	entries  map[windowTopologyCacheKey]*windowTopology
	order    []windowTopologyCacheKey
	next     int
	capacity int
}

func newWindowTopologyCache(capacity int) *windowTopologyCache {
	return &windowTopologyCache{
		entries:  make(map[windowTopologyCacheKey]*windowTopology, capacity),
		order:    make([]windowTopologyCacheKey, 0, capacity),
		capacity: capacity,
	}
}

func (c *windowTopologyCache) get(key windowTopologyCacheKey) (*windowTopology, bool) {
	topology, ok := c.entries[key]
	return topology, ok
}

func (c *windowTopologyCache) put(key windowTopologyCacheKey, topology *windowTopology) {
	if _, ok := c.entries[key]; ok {
		c.entries[key] = topology
		return
	}
	if len(c.order) < c.capacity {
		c.order = append(c.order, key)
	} else {
		delete(c.entries, c.order[c.next])
		c.order[c.next] = key
		c.next = (c.next + 1) % c.capacity
	}
	c.entries[key] = topology
}

func (c *windowTopologyCache) clear() {
	if c == nil {
		return
	}
	clear(c.entries)
	c.order = c.order[:0]
	c.next = 0
}

func (c *windowTopologyCache) len() int {
	return len(c.entries)
}
