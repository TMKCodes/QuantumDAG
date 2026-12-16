package daawindowstore

import (
	"encoding/binary"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database/serialization"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/lrucachehashpairtoblockghostdagdatahashpair"
	"github.com/QuantumDAG/QDAG/v2/util/staging"
	"github.com/cockroachdb/errors"
)

var bucketName = []byte("daa-window")

// errAbsentDAAWindowBlock is returned for a lookup the absent set answers. It is made once: the database's
// not-found error wrapped with a stack trace per call cost more than the lookup itself.
var errAbsentDAAWindowBlock = errors.WithMessage(database.ErrNotFound, "DAA window block does not exist in db")

// absentCapacity bounds each generation of the absent set.
const absentCapacity = 1 << 16

type daaWindowStore struct {
	shardID model.StagingShardID
	cache   *lrucachehashpairtoblockghostdagdatahashpair.LRUCache
	bucket  model.DBBucket

	// absent holds keys the database was found not to have. Only blocks with trusted data have a DAA window
	// in this store, yet calculateBlockWindowHeap asks it about every block it walks down the selected chain:
	// during a nearly-synced IBD that was thousands of database misses per block body - half the node's CPU.
	// A key leaves the set when a pair is staged for it, so a later commit is never hidden; a staging area
	// discarded after that costs one database read the next time the key is asked for. Two generations bound
	// it, like the window memos.
	absent         map[dbKey]struct{}
	absentPrevious map[dbKey]struct{}
}

// New instantiates a new BlocksWithTrustedDataDAAWindowStore
func New(prefixBucket model.DBBucket, cacheSize int, preallocate bool) model.BlocksWithTrustedDataDAAWindowStore {
	return &daaWindowStore{
		shardID: staging.GenerateShardingID(),
		cache:   lrucachehashpairtoblockghostdagdatahashpair.New(cacheSize, preallocate),
		bucket:  prefixBucket.Bucket(bucketName),
		absent:  make(map[dbKey]struct{}),
	}
}

func (daaws *daaWindowStore) isKnownAbsent(key dbKey) bool {
	if _, ok := daaws.absent[key]; ok {
		return true
	}
	if _, ok := daaws.absentPrevious[key]; ok {
		daaws.addAbsent(key)
		return true
	}
	return false
}

func (daaws *daaWindowStore) addAbsent(key dbKey) {
	if len(daaws.absent) >= absentCapacity {
		daaws.absentPrevious = daaws.absent
		daaws.absent = make(map[dbKey]struct{}, absentCapacity)
	}
	daaws.absent[key] = struct{}{}
}

func (daaws *daaWindowStore) Stage(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash, index uint64, pair *externalapi.BlockGHOSTDAGDataHashPair) {
	stagingShard := daaws.stagingShard(stagingArea)

	key := newDBKey(blockHash, index)
	delete(daaws.absent, key)
	delete(daaws.absentPrevious, key)
	if _, ok := stagingShard.toAdd[key]; !ok {
		stagingShard.toAdd[key] = pair
		daaws.cache.Add(blockHash, index, pair)
	}
}

func (daaws *daaWindowStore) DAAWindowBlock(dbContext model.DBReader, stagingArea *model.StagingArea, blockHash *externalapi.DomainHash, index uint64) (*externalapi.BlockGHOSTDAGDataHashPair, error) {
	stagingShard := daaws.stagingShard(stagingArea)

	dbKey := newDBKey(blockHash, index)
	pair, ok := stagingShard.toAdd[dbKey]
	if ok && pair != nil {
		return pair, nil
	}
	pairCached, ok := daaws.cache.Get(blockHash, index)
	if ok && pairCached != nil {
		return pairCached, nil
	}

	if daaws.isKnownAbsent(dbKey) {
		return nil, errAbsentDAAWindowBlock
	}

	pairBytes, err := dbContext.Get(daaws.key(dbKey))
	if errors.Is(err, database.ErrNotFound) {
		daaws.addAbsent(dbKey)
		return nil, errors.Wrapf(err, "DAA window %s does not exist in db", blockHash)
	}
	if err != nil {
		return nil, err
	}

	pairDeserialized, err := deserializePairBytes(pairBytes)
	if err != nil {
		return nil, err
	}

	daaws.cache.Add(blockHash, index, pairDeserialized)
	return pairDeserialized, nil
}

func deserializePairBytes(pairBytes []byte) (*externalapi.BlockGHOSTDAGDataHashPair, error) {
	dbPair := &serialization.DbBlockGHOSTDAGDataHashPair{}
	err := dbPair.UnmarshalVT(pairBytes)
	if err != nil {
		return nil, err
	}

	return serialization.DbBlockGHOSTDAGDataHashPairToBlockGHOSTDAGDataHashPair(dbPair)
}

func (daaws *daaWindowStore) IsStaged(stagingArea *model.StagingArea) bool {
	return daaws.stagingShard(stagingArea).isStaged()
}

func (daaws *daaWindowStore) UnstageAll(stagingArea *model.StagingArea) {
	stagingShard := daaws.stagingShard(stagingArea)
	stagingShard.toAdd = make(map[dbKey]*externalapi.BlockGHOSTDAGDataHashPair)
}

func (daaws *daaWindowStore) key(key dbKey) model.DBKey {
	var keyIndexBytes [8]byte
	binary.LittleEndian.PutUint64(keyIndexBytes[:], key.index)
	return daaws.bucket.Bucket(key.blockHash.ByteSlice()).Key(keyIndexBytes[:])
}

func (daaws *daaWindowStore) CacheLen() int {
	return daaws.cache.Len()
}
