package model

import (
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/pkg/errors"
)

// StagingShard is an interface that enables every store to have it's own Commit logic
// See StagingArea for more details
type StagingShard interface {
	Commit(dbTx DBTransaction) error
}

// StagingShardID is used to identify each of the store's staging shards
type StagingShardID uint64

// StagingArea is single changeset inside the consensus database, similar to a transaction in a classic database.
// Each StagingArea consists of multiple StagingShards, one for each dataStore that has any changes within it.
// To enable maximum flexibility for all stores, each has to define it's own Commit method, and pass it to the
// StagingArea through the relevant StagingShard.
//
// When the StagingArea is being Committed, it goes over all it's shards, and commits those one-by-one.
// Since Commit happens in a DatabaseTransaction, a StagingArea is atomic.
type StagingArea struct {
	mutex       sync.RWMutex
	shards      map[StagingShardID]StagingShard
	isCommitted bool
}

// NewStagingArea creates a new, empty staging area.
func NewStagingArea() *StagingArea {
	return &StagingArea{
		shards:      make(map[StagingShardID]StagingShard),
		isCommitted: false,
	}
}

// GetOrCreateShard attempts to retrieve a shard with the given name.
// If it does not exist - a new shard is created using `createFunc`.
// Concurrent calls to this method for the same or different IDs are safe.
func (sa *StagingArea) GetOrCreateShard(shardID StagingShardID, createFunc func() StagingShard) StagingShard {
	sa.mutex.RLock()
	shard, ok := sa.shards[shardID]
	sa.mutex.RUnlock()
	if ok {
		return shard
	}

	sa.mutex.Lock()
	defer sa.mutex.Unlock()

	shard, ok = sa.shards[shardID]
	if !ok {
		shard = createFunc()
		sa.shards[shardID] = shard
	}
	return shard
}

// Commit goes over all the Shards in the StagingArea and commits them, inside the provided database transaction.
// Note: the transaction itself is not committed, this is the callers responsibility to commit it.
//
// The shards commit concurrently. Each one serializes its own store's staged data and writes it under its
// own store's key prefix, so no two shards write the same key, and none reads what another writes; the
// order between them was already arbitrary (map order). Serialization dominates a large commit - a block
// of many transactions stages its UTXO diff, acceptance data and the virtual UTXO diff in three shards -
// and it ran on one core under the consensus lock. The transaction itself is not safe for concurrent use,
// so the shards share it through synchronizedDBTransaction.
func (sa *StagingArea) Commit(dbTx DBTransaction) error {
	sa.mutex.Lock()
	defer sa.mutex.Unlock()

	if sa.isCommitted {
		return errors.New("Attempt to call Commit on already committed stagingArea")
	}

	err := commitShards(sa.shards, dbTx)
	if err != nil {
		return err
	}

	sa.isCommitted = true

	return nil
}

func commitShards(shards map[StagingShardID]StagingShard, dbTx DBTransaction) error {
	workers := min(runtime.GOMAXPROCS(0), len(shards))
	if workers <= 1 {
		for _, shard := range shards {
			err := shard.Commit(dbTx)
			if err != nil {
				return err
			}
		}
		return nil
	}

	list := make([]StagingShard, 0, len(shards))
	for _, shard := range shards {
		list = append(list, shard)
	}
	shared := &synchronizedDBTransaction{DBTransaction: dbTx}
	errs := make([]error, len(list))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				i := int(next.Add(1) - 1)
				if i >= len(list) {
					return
				}
				errs[i] = list[i].Commit(shared)
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// synchronizedDBTransaction serializes access to a DBTransaction shared by concurrently committing
// shards. A cursor is created under the lock but iterated without it; no shard opens one while
// committing.
type synchronizedDBTransaction struct {
	DBTransaction
	mutex sync.Mutex
}

func (tx *synchronizedDBTransaction) Get(key DBKey) ([]byte, error) {
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	return tx.DBTransaction.Get(key)
}

func (tx *synchronizedDBTransaction) Has(key DBKey) (bool, error) {
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	return tx.DBTransaction.Has(key)
}

func (tx *synchronizedDBTransaction) Cursor(bucket DBBucket) (DBCursor, error) {
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	return tx.DBTransaction.Cursor(bucket)
}

func (tx *synchronizedDBTransaction) Put(key DBKey, value []byte) error {
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	return tx.DBTransaction.Put(key, value)
}

func (tx *synchronizedDBTransaction) Delete(key DBKey) error {
	tx.mutex.Lock()
	defer tx.mutex.Unlock()
	return tx.DBTransaction.Delete(key)
}
