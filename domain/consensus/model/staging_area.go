package model

import (
	"sync"

	"github.com/pkg/errors"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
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
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "staging_area.GetOrCreateShard.sa.mutex.RLock")
	shard, ok := sa.shards[shardID]
	sa.mutex.RUnlock()
	_lockTiming1()
	if ok {
		return shard
	}

	sa.mutex.Lock()
	_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "staging_area.GetOrCreateShard.sa.mutex.Lock")
	defer _lockTiming2()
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
func (sa *StagingArea) Commit(dbTx DBTransaction) error {
	sa.mutex.Lock()
	_lockTiming3 := logger.LogAndMeasureExecutionTime(log, "staging_area.Commit.sa.mutex.Lock")
	defer _lockTiming3()
	defer sa.mutex.Unlock()

	if sa.isCommitted {
		return errors.New("Attempt to call Commit on already committed stagingArea")
	}

	for _, shard := range sa.shards {
		err := shard.Commit(dbTx)
		if err != nil {
			return err
		}
	}

	sa.isCommitted = true

	return nil
}
