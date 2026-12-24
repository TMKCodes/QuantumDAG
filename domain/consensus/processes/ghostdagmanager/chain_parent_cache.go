package ghostdagmanager

import (
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// committedChainParentCacheCapacity bounds the choices ChooseSelectedParentCached keeps. Virtual resolution asks about
// a few tips per group, so this covers thousands of tips, at about 100 bytes a choice.
const committedChainParentCacheCapacity = 4096

// committedChainParentCache keeps chain-parent choices among committed blocks from one block insertion to the next,
// evicting the oldest first. It rests on the same assumption as boundedLCACache, that a committed block's GHOSTDAG data
// never changes, and is cleared with it where that does not hold (see ghostdagManager.ClearPersistentLCACache).
type committedChainParentCache struct {
	mutex    sync.Mutex
	choices  map[chainParentMemoKey]*externalapi.DomainHash
	order    []chainParentMemoKey
	next     int
	capacity int
}

func newCommittedChainParentCache(capacity int) *committedChainParentCache {
	// Nothing is allocated up front: there is a ghostdagManager for every block level, and only level 0 uses this.
	return &committedChainParentCache{choices: make(map[chainParentMemoKey]*externalapi.DomainHash), capacity: capacity}
}

func (c *committedChainParentCache) get(key chainParentMemoKey) (*externalapi.DomainHash, bool) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	choice, ok := c.choices[key]
	return choice, ok
}

func (c *committedChainParentCache) put(key chainParentMemoKey, choice *externalapi.DomainHash) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if _, ok := c.choices[key]; !ok {
		if len(c.order) < c.capacity {
			c.order = append(c.order, key)
		} else {
			delete(c.choices, c.order[c.next])
			c.order[c.next] = key
			c.next = (c.next + 1) % c.capacity
		}
	}
	c.choices[key] = choice
}

func (c *committedChainParentCache) clear() {
	if c == nil { // as in managers tests build by hand
		return
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	clear(c.choices)
	c.order = nil
	c.next = 0
}

// ChooseSelectedParentCached is ChooseSelectedParent for a set of blocks likely to be asked about again after more
// blocks are added, such as a group of tips nothing merges. The choice depends only on the past of blockHashes, so for
// blocks that are all committed it is kept across staging areas.
func (gm *ghostdagManager) ChooseSelectedParentCached(stagingArea *model.StagingArea,
	blockHashes ...*externalapi.DomainHash,
) (*externalapi.DomainHash, error) {
	for _, blockHash := range blockHashes {
		if blockHash == nil || blockHash.Equal(model.VirtualBlockHash) {
			return gm.ChooseSelectedParent(stagingArea, blockHashes...)
		}
		isCommitted, err := gm.ghostdagDataStore.HasCommitted(gm.databaseContext, blockHash, false)
		if err != nil {
			return nil, err
		}
		if !isCommitted {
			return gm.ChooseSelectedParent(stagingArea, blockHashes...)
		}
	}
	key := newChainParentMemoKey(blockHashes)
	if choice, ok := gm.committedChainParentCache.get(key); ok {
		return choice, nil
	}
	choice, err := gm.ChooseSelectedParent(stagingArea, blockHashes...)
	if err != nil {
		return nil, err
	}
	gm.committedChainParentCache.put(key, choice)
	return choice, nil
}
