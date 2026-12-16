package difficultymanager

import (
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// timeBitsCacheShardCount spreads the cache over independently locked shards, picked by the block
// hash, so concurrent readers almost never touch the same lock.
const timeBitsCacheShardCount = 64

// timeBitsCache maps a block hash to the two header fields the DAA window reads: its timestamp and its
// bits. A hash commits to its header, so an entry can never become stale: whatever staging area or
// database the header was first read from, any header with that hash has the same timestamp and bits.
// The cache is therefore safe to fill from a staging area that is later discarded, and to read without
// the consensus lock.
//
// Every block's DAA window is difficultyAdjustmentWindowSize blocks (5280 at 10 blocks per second), and
// a window is built for each validated block, for each virtual update, for each block template and for
// GetVirtualInfo. Reading those fields through the block header store cost an LRU lookup (which reorders
// the list, so it needs the consensus lock) and, whenever the header cache had been churned by other
// reads, a database read and a header decode per window block. That was a third of a relaying node's CPU,
// all of it under the consensus lock, and a miner's template requests doubled it.
//
// Each shard keeps two generations: lookups check the current one and then the previous one, promoting
// a hit, and when the current generation is full it becomes the previous one and the oldest is dropped.
// That bounds the size at twice the capacity with no per-entry bookkeeping, and keeps every block that a
// recent window used.
type timeBitsCache struct {
	shards [timeBitsCacheShardCount]timeBitsCacheShard
}

type timeBitsCacheShard struct {
	lock     sync.RWMutex
	current  map[externalapi.DomainHash]difficultyBlock
	previous map[externalapi.DomainHash]difficultyBlock
	capacity int
}

func newTimeBitsCache(capacity int) *timeBitsCache {
	shardCapacity := max(capacity/timeBitsCacheShardCount, 16)
	cache := &timeBitsCache{}
	for i := range cache.shards {
		cache.shards[i].capacity = shardCapacity
		cache.shards[i].current = make(map[externalapi.DomainHash]difficultyBlock, shardCapacity)
	}
	return cache
}

func (c *timeBitsCache) shard(hash *externalapi.DomainHash) *timeBitsCacheShard {
	// Block hashes are uniformly distributed, so any word of them picks a shard evenly. Uint32Array
	// returns by value, so this does not allocate.
	return &c.shards[hash.Uint32Array()[0]%timeBitsCacheShardCount]
}

func (c *timeBitsCache) get(hash *externalapi.DomainHash) (difficultyBlock, bool) {
	shard := c.shard(hash)
	shard.lock.RLock()
	block, ok := shard.current[*hash]
	if ok {
		shard.lock.RUnlock()
		return block, true
	}
	block, ok = shard.previous[*hash]
	shard.lock.RUnlock()
	if ok {
		// Promote it, so a block every window still uses survives the next generation change.
		c.add(hash, block)
	}
	return block, ok
}

func (c *timeBitsCache) add(hash *externalapi.DomainHash, block difficultyBlock) {
	shard := c.shard(hash)
	shard.lock.Lock()
	defer shard.lock.Unlock()
	if _, ok := shard.current[*hash]; ok {
		return
	}
	if len(shard.current) >= shard.capacity {
		shard.previous = shard.current
		shard.current = make(map[externalapi.DomainHash]difficultyBlock, shard.capacity)
	}
	shard.current[*hash] = block
}
