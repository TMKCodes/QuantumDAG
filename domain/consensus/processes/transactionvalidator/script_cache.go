package transactionvalidator

import (
	"golang.org/x/crypto/blake2b"
	"hash/maphash"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
)

const (
	// maxScriptCacheShards is the upper bound on the number of cache shards.
	maxScriptCacheShards = 32
	// minEntriesPerScriptCacheShard is the minimum entries per shard before
	// adding another shard.
	minEntriesPerScriptCacheShard = 512
)

// scriptCacheSize sizes the per-input script validation cache. A validated
// input is cached once and reused on every subsequent validation of the same
// transaction input (mempool admission, template building, block acceptance,
// merge-set acceptance). With 50,000 entries and random eviction this bounds
// memory while keeping repeat validations free. Each entry is a fixed-size key
// (about 100 bytes) with no pointers, so 50,000 entries is roughly 5-10 MB.
const scriptCacheSize = 50_000

// scriptCacheKey is the content-addressed key of a per-input script validation
// result. It commits to everything the script engine verdict depends on: the
// transaction id (outpoints, sequences, outputs, locktime, version, payload --
// note TransactionID deliberately excludes signature scripts), the input index,
// the input's signature script (hashed, since it is not part of the txid), the
// referenced UTXO's script public key (hashed so it is usable as a map key),
// its version, and the script flags. Any change that could alter the verdict
// naturally misses without manual invalidation.
type scriptCacheKey struct {
	txid            externalapi.DomainTransactionID
	inputIndex      int
	signatureScript [blake2b.Size256]byte
	scriptPubKey    [blake2b.Size256]byte
	scriptVersion   uint16
	flags           txscript.ScriptFlags
}

// scriptCacheShard is one shard of the script validation cache, guarded by its
// own RWMutex so readers and writers on different shards never contend.
type scriptCacheShard struct {
	lock      sync.RWMutex
	entries   map[scriptCacheKey]struct{}
	maxEntries uint
}

// scriptCache caches validated (nil-error) per-input script results. Only
// passing validations are recorded, so error wrapping, messages, and
// input-index ordering remain identical to uncached execution. A hit means this
// node already established the input is valid; a miss falls through to the
// engine and the result is recorded only when nil.
//
// NOTE: This function is safe for concurrent access.
type scriptCache struct {
	shards     []scriptCacheShard
	shardSeed  maphash.Seed
	maxEntries uint
}

// NewScriptCache creates a new script validation cache holding at most
// maxEntries validated input results, with random eviction when full.
func NewScriptCache(maxEntries uint) *scriptCache {
	shardCount := 1
	for shardCount < maxScriptCacheShards && maxEntries >= uint(shardCount*2*minEntriesPerScriptCacheShard) {
		shardCount *= 2
	}

	cache := &scriptCache{
		shards:     make([]scriptCacheShard, shardCount),
		shardSeed:  maphash.MakeSeed(),
		maxEntries: maxEntries,
	}

	shardCapacity := maxEntries / uint(shardCount)
	extraCapacity := maxEntries % uint(shardCount)
	for i := range cache.shards {
		capacity := shardCapacity
		if uint(i) < extraCapacity {
			capacity++
		}
		cache.shards[i].maxEntries = capacity
		cache.shards[i].entries = make(map[scriptCacheKey]struct{}, int(capacity))
	}

	return cache
}

func (c *scriptCache) shardFor(key scriptCacheKey) *scriptCacheShard {
	index := maphash.Comparable(c.shardSeed, key) & uint64(len(c.shards)-1)
	return &c.shards[index]
}

// Exists reports whether the given input was previously validated successfully
// and is present in the cache.
func (c *scriptCache) Exists(key scriptCacheKey) bool {
	shard := c.shardFor(key)
	shard.lock.RLock()
	_, ok := shard.entries[key]
	shard.lock.RUnlock()
	return ok
}

// Add records a successfully validated input in the cache. In the event the
// cache is full, an existing entry is randomly evicted to make room.
func (c *scriptCache) Add(key scriptCacheKey) {
	if c.maxEntries == 0 {
		return
	}
	shard := c.shardFor(key)
	shard.lock.Lock()
	defer shard.lock.Unlock()
	if _, exists := shard.entries[key]; !exists && uint(len(shard.entries)) >= shard.maxEntries {
		for evicted := range shard.entries {
			delete(shard.entries, evicted)
			break
		}
	}
	shard.entries[key] = struct{}{}
}
