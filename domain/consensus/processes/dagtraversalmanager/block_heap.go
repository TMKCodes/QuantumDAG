package dagtraversalmanager

import (
	"container/heap"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database"
)

func blockGHOSTDAGDataHashPairLess(left, right *externalapi.BlockGHOSTDAGDataHashPair, gm model.GHOSTDAGManager) bool {
	return gm.Less(left.Hash, left.GHOSTDAGData, right.Hash, right.GHOSTDAGData)
}

// baseHeap is an implementation for heap.Interface that sorts blocks by GHOSTDAGManager.Less (blue work, then
// hash). The up and down heaps built on it are traversal orders - for virtual parent candidates, pruning and the
// pruning proof's level DAGs - and decide no fork choice. The DAA window does not use them (sizedUpBlockHeap).
type baseHeap struct {
	slice           []*externalapi.BlockGHOSTDAGDataHashPair
	ghostdagManager model.GHOSTDAGManager
}

func (h *baseHeap) Len() int      { return len(h.slice) }
func (h *baseHeap) Swap(i, j int) { h.slice[i], h.slice[j] = h.slice[j], h.slice[i] }

func (h *baseHeap) Push(x any) {
	h.slice = append(h.slice, x.(*externalapi.BlockGHOSTDAGDataHashPair))
}

func (h *baseHeap) Pop() any {
	oldSlice := h.slice
	oldLength := len(oldSlice)
	popped := oldSlice[oldLength-1]
	h.slice = oldSlice[0 : oldLength-1]
	return popped
}

// peek returns the block with lowest blueWork+hash from this heap without removing it
func (h *baseHeap) peek() *externalapi.BlockGHOSTDAGDataHashPair {
	return h.slice[0]
}

// upHeap extends baseHeap to include Less operation that traverses from bottom to top
type upHeap struct{ baseHeap }

func (h *upHeap) Less(i, j int) bool {
	heapNodeI := h.slice[i]
	heapNodeJ := h.slice[j]
	return blockGHOSTDAGDataHashPairLess(heapNodeI, heapNodeJ, h.ghostdagManager)
}

// downHeap extends baseHeap to include Less operation that traverses from top to bottom
type downHeap struct{ baseHeap }

func (h *downHeap) Less(i, j int) bool {
	heapNodeI := h.slice[i]
	heapNodeJ := h.slice[j]
	return !blockGHOSTDAGDataHashPairLess(heapNodeI, heapNodeJ, h.ghostdagManager)
}

// blockHeap represents a mutable heap of blocks, sorted by their blueWork+hash
type blockHeap struct {
	impl          heap.Interface
	ghostdagStore model.GHOSTDAGDataStore
	dbContext     model.DBReader
	stagingArea   *model.StagingArea
}

// NewDownHeap initializes and returns a new blockHeap
func (dtm *dagTraversalManager) NewDownHeap(stagingArea *model.StagingArea) model.BlockHeap {
	h := blockHeap{
		impl:          &downHeap{baseHeap{ghostdagManager: dtm.ghostdagManager}},
		ghostdagStore: dtm.ghostdagDataStore,
		dbContext:     dtm.databaseContext,
		stagingArea:   stagingArea,
	}
	heap.Init(h.impl)
	return &h
}

// NewUpHeap initializes and returns a new blockHeap
func (dtm *dagTraversalManager) NewUpHeap(stagingArea *model.StagingArea) model.BlockHeap {
	h := blockHeap{
		impl:          &upHeap{baseHeap{ghostdagManager: dtm.ghostdagManager}},
		ghostdagStore: dtm.ghostdagDataStore,
		dbContext:     dtm.databaseContext,
		stagingArea:   stagingArea,
	}
	heap.Init(h.impl)
	return &h
}

// Pop removes the block with lowest blueWork+hash from this heap and returns it
func (bh *blockHeap) Pop() *externalapi.DomainHash {
	return heap.Pop(bh.impl).(*externalapi.BlockGHOSTDAGDataHashPair).Hash
}

// Push pushes the block onto the heap
func (bh *blockHeap) Push(blockHash *externalapi.DomainHash) error {
	ghostdagData, err := bh.ghostdagStore.Get(bh.dbContext, bh.stagingArea, blockHash, false)
	if database.IsNotFoundError(err) {
		log.Infof("Push failed to retrieve with %s\n", blockHash)
		return err
	}
	if err != nil {
		return err
	}

	heap.Push(bh.impl, &externalapi.BlockGHOSTDAGDataHashPair{
		Hash:         blockHash,
		GHOSTDAGData: ghostdagData,
	})

	return nil
}

func (bh *blockHeap) PushSlice(blockHashes []*externalapi.DomainHash) error {
	for _, blockHash := range blockHashes {
		err := bh.Push(blockHash)
		if err != nil {
			return err
		}
	}
	return nil
}

// Len returns the length of this heap
func (bh *blockHeap) Len() int {
	return bh.impl.Len()
}

// ToSlice copies this heap to a slice
func (bh *blockHeap) ToSlice() []*externalapi.DomainHash {
	length := bh.Len()
	hashes := make([]*externalapi.DomainHash, length)
	for i := range length {
		hashes[i] = bh.Pop()
	}
	return hashes
}

// sizedUpBlockHeap holds the DAA window: the windowSize blocks of a block's past with the highest DAA
// score, ties to the larger hash. Its root is the lowest-ranked block, the one a better block displaces.
//
// DAA score is a block's past size (see difficultymanager.calculateDaaScoreAndAddedBlocks), so it grows
// strictly along every DAG edge and a block outranks everything in its own past. Blue work is not used:
// it follows the colouring, and with DAGKnight choosing chain parents by rank a block can carry less of
// it than a block it merges.
type sizedUpBlockHeap struct {
	impl          daaWindowHeap
	ghostdagStore model.GHOSTDAGDataStore
	headerStore   model.BlockHeaderStore
	dbContext     model.DBReader
	stagingArea   *model.StagingArea
}

// daaWindowLess orders DAA window candidates by DAA score, then hash.
func daaWindowLess(a, b *externalapi.BlockGHOSTDAGDataHashPair) bool {
	if a.DAAScore != b.DAAScore {
		return a.DAAScore < b.DAAScore
	}
	return a.Hash.Less(b.Hash)
}

// daaWindowHeap is a min-heap of DAA window candidates under daaWindowLess.
type daaWindowHeap struct {
	slice []*externalapi.BlockGHOSTDAGDataHashPair
}

func (h *daaWindowHeap) Len() int           { return len(h.slice) }
func (h *daaWindowHeap) Less(i, j int) bool { return daaWindowLess(h.slice[i], h.slice[j]) }
func (h *daaWindowHeap) Swap(i, j int)      { h.slice[i], h.slice[j] = h.slice[j], h.slice[i] }
func (h *daaWindowHeap) Push(x any) {
	h.slice = append(h.slice, x.(*externalapi.BlockGHOSTDAGDataHashPair))
}

func (h *daaWindowHeap) Pop() any {
	oldSlice := h.slice
	oldLength := len(oldSlice)
	popped := oldSlice[oldLength-1]
	h.slice = oldSlice[0 : oldLength-1]
	return popped
}

// newSizedUpHeap initializes and returns a new sizedUpBlockHeap
func (dtm *dagTraversalManager) newSizedUpHeap(stagingArea *model.StagingArea, capacity int) *sizedUpBlockHeap {
	h := sizedUpBlockHeap{
		impl:          daaWindowHeap{slice: make([]*externalapi.BlockGHOSTDAGDataHashPair, 0, capacity)},
		ghostdagStore: dtm.ghostdagDataStore,
		headerStore:   dtm.blockHeaderStore,
		dbContext:     dtm.databaseContext,
		stagingArea:   stagingArea,
	}
	heap.Init(&h.impl)
	return &h
}

func (dtm *dagTraversalManager) newSizedUpHeapFromSlice(stagingArea *model.StagingArea, slice []*externalapi.BlockGHOSTDAGDataHashPair) *sizedUpBlockHeap {
	sliceClone := make([]*externalapi.BlockGHOSTDAGDataHashPair, len(slice), cap(slice))
	copy(sliceClone, slice)
	h := sizedUpBlockHeap{
		impl:          daaWindowHeap{slice: sliceClone},
		ghostdagStore: dtm.ghostdagDataStore,
		headerStore:   dtm.blockHeaderStore,
		dbContext:     dtm.databaseContext,
		stagingArea:   stagingArea,
	}
	return &h
}

// pop removes the lowest-ranked block from this heap and returns it
func (sbh *sizedUpBlockHeap) pop() *externalapi.DomainHash {
	return heap.Pop(&sbh.impl).(*externalapi.BlockGHOSTDAGDataHashPair).Hash
}

// tryPushWithGHOSTDAGData is just like tryPush but the caller provides the ghostdagData of the block.
// The block's DAA score is read from its header, which every block of a window has, trusted-window
// blocks included (validateAndInsertBlockWithTrustedData stores their headers).
func (sbh *sizedUpBlockHeap) tryPushWithGHOSTDAGData(blockHash *externalapi.DomainHash,
	ghostdagData *externalapi.BlockGHOSTDAGData,
) (bool, error) {
	header, err := sbh.headerStore.BlockHeader(sbh.dbContext, sbh.stagingArea, blockHash)
	if err != nil {
		return false, err
	}
	timeInMilliseconds, bits := header.TimeAndBits()
	node := &externalapi.BlockGHOSTDAGDataHashPair{
		Hash:               blockHash,
		GHOSTDAGData:       ghostdagData,
		DAAScore:           header.DAAScore(),
		TimeInMilliseconds: timeInMilliseconds,
		Bits:               bits,
		HasTimeAndBits:     true,
	}
	if len(sbh.impl.slice) == cap(sbh.impl.slice) {
		if len(sbh.impl.slice) == 0 {
			return false, nil
		}
		// if the heap is full, and the new block is less than the minimum, return false
		if daaWindowLess(node, sbh.impl.slice[0]) {
			return false, nil
		}
		sbh.pop()
	}
	heap.Push(&sbh.impl, node)
	return true, nil
}

// tryPush tries to push the block onto the heap, if the heap is full and it's less than the minimum it rejects it
func (sbh *sizedUpBlockHeap) tryPush(blockHash *externalapi.DomainHash) (bool, error) {
	ghostdagData, err := sbh.ghostdagStore.Get(sbh.dbContext, sbh.stagingArea, blockHash, false)
	if database.IsNotFoundError(err) {
		log.Infof("tryPush failed to retrieve with %s\n", blockHash)
		return false, err
	}
	if err != nil {
		return false, err
	}
	return sbh.tryPushWithGHOSTDAGData(blockHash, ghostdagData)
}
