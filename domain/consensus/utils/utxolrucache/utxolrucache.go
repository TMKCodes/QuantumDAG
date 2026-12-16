package utxolrucache

import (
	"hash/maphash"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
)

const (
	maxCacheShards = 32
	// Keep small caches from losing usable capacity to uneven shard distribution.
	minEntriesPerShard = 512
)

type cacheShard struct {
	lock     sync.RWMutex
	cache    map[externalapi.DomainOutpoint]externalapi.UTXOEntry
	capacity int
}

// LRUCache is a least-recently-used cache for UTXO entries
// indexed by DomainOutpoint
type LRUCache struct {
	shards    []cacheShard
	shardSeed maphash.Seed
}

// New creates a new LRUCache
func New(capacity int, preallocate bool) *LRUCache {
	shardCount := 1
	for shardCount < maxCacheShards && capacity >= shardCount*2*minEntriesPerShard {
		shardCount *= 2
	}
	cache := &LRUCache{
		shards:    make([]cacheShard, shardCount),
		shardSeed: maphash.MakeSeed(),
	}
	// Partition the configured capacity exactly across shards.
	shardCapacity := capacity / shardCount
	extraCapacity := capacity % shardCount

	for i := range cache.shards {
		currentCapacity := shardCapacity
		if i < extraCapacity {
			currentCapacity++
		}

		var entries map[externalapi.DomainOutpoint]externalapi.UTXOEntry
		if preallocate {
			entries = make(map[externalapi.DomainOutpoint]externalapi.UTXOEntry, currentCapacity+1)
		} else {
			entries = make(map[externalapi.DomainOutpoint]externalapi.UTXOEntry)
		}
		cache.shards[i].cache = entries
		cache.shards[i].capacity = currentCapacity
	}

	return cache
}

func (c *LRUCache) shardFor(key *externalapi.DomainOutpoint) *cacheShard {
	hash := maphash.Comparable(c.shardSeed, *key)
	return &c.shards[hash&uint64(len(c.shards)-1)]
}

// Add adds an entry to the LRUCache
func (c *LRUCache) Add(key *externalapi.DomainOutpoint, value externalapi.UTXOEntry) {
	shard := c.shardFor(key)
	shard.lock.Lock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "utxolrucache.Add.shard.lock.Lock")
	defer _lockTiming1()
	defer shard.lock.Unlock()

	shard.cache[*key] = value
	if len(shard.cache) > shard.capacity {
		shard.evictRandom()
	}
}

// Get returns the entry for the given key, or (nil, false) otherwise
func (c *LRUCache) Get(key *externalapi.DomainOutpoint) (externalapi.UTXOEntry, bool) {
	shard := c.shardFor(key)
	shard.lock.RLock()
	_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "utxolrucache.Get.shard.lock.RLock")
	defer _lockTiming2()
	defer shard.lock.RUnlock()

	value, ok := shard.cache[*key]
	if !ok {
		return nil, false
	}
	return value, true
}

// Has returns whether the LRUCache contains the given key
func (c *LRUCache) Has(key *externalapi.DomainOutpoint) bool {
	shard := c.shardFor(key)
	shard.lock.RLock()
	_lockTiming3 := logger.LogAndMeasureExecutionTime(log, "utxolrucache.Has.shard.lock.RLock")
	defer _lockTiming3()
	defer shard.lock.RUnlock()

	_, ok := shard.cache[*key]
	return ok
}

// Remove removes the entry for the the given key. Does nothing if
// the entry does not exist
func (c *LRUCache) Remove(key *externalapi.DomainOutpoint) {
	shard := c.shardFor(key)
	shard.lock.Lock()
	_lockTiming4 := logger.LogAndMeasureExecutionTime(log, "utxolrucache.Remove.shard.lock.Lock")
	defer _lockTiming4()
	defer shard.lock.Unlock()

	delete(shard.cache, *key)
}

// Clear clears the cache
func (c *LRUCache) Clear() {
	onEnd := make([]func(), len(c.shards))
	for i := range c.shards {
		c.shards[i].lock.Lock()
		onEnd[i] = logger.LogAndMeasureExecutionTime(log, "utxolrucache.Clear.c.shards[i].lock.Lock")
	}
	for i := range c.shards {
		clear(c.shards[i].cache)
	}
	for i := len(c.shards) - 1; i >= 0; i-- {
		c.shards[i].lock.Unlock()
		onEnd[i]()
	}
}

// Caller must hold shard.lock.
func (shard *cacheShard) evictRandom() {
	var keyToEvict externalapi.DomainOutpoint
	for key := range shard.cache {
		keyToEvict = key
		break
	}
	delete(shard.cache, keyToEvict)
}

func (c *LRUCache) Len() int {
	onEnd := make([]func(), len(c.shards))
	for i := range c.shards {
		c.shards[i].lock.RLock()
		onEnd[i] = logger.LogAndMeasureExecutionTime(log, "utxolrucache.Len.c.shards[i].lock.RLock")
	}

	length := 0
	for i := range c.shards {
		length += len(c.shards[i].cache)
	}
	for i := len(c.shards) - 1; i >= 0; i-- {
		c.shards[i].lock.RUnlock()
		onEnd[i]()
	}
	return length
}
