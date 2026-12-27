package blockheader

import (
	"math/big"
	"sync/atomic"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/pow"
)

type blockHeader struct {
	version              uint16
	parents              []externalapi.BlockLevelParents
	hashMerkleRoot       *externalapi.DomainHash
	acceptedIDMerkleRoot *externalapi.DomainHash
	utxoCommitment       *externalapi.DomainHash
	timeInMilliseconds   int64
	bits                 uint32
	nonce                uint64
	daaScore             uint64
	blueScore            uint64
	blueWork             *big.Int
	pruningPoint         *externalapi.DomainHash

	// cachedBlockLevel holds the block level and the maximum it was computed for
	// (packBlockLevel), or zero when it is not cached yet. BlockLevel fills it lazily on a header that is otherwise
	// read-only, and such headers are shared between goroutines: the
	// dagconfig genesis header is validated by every consensus instance
	// built from the same params, so the cache has to be atomic.
	cachedBlockLevel atomic.Int64
	// computedPoWValue is the proof-of-work value BlockLevel computed from this header's fields, or nil.
	// Block validation asks for the level before it checks the proof of work, and reuses the value
	// through ComputedPoWValue instead of hashing the header a second time. Atomic like cachedBlockLevel.
	computedPoWValue atomic.Pointer[big.Int]
	isPoWValueCached bool
	powValue         *big.Int
}

func (bh *blockHeader) TimeAndBits() (int64, uint32) {
	return bh.timeInMilliseconds, bh.bits
}

func (bh *blockHeader) BlueScore() uint64 {
	return bh.blueScore
}

func (bh *blockHeader) PruningPoint() *externalapi.DomainHash {
	return bh.pruningPoint
}

func (bh *blockHeader) DAAScore() uint64 {
	return bh.daaScore
}

func (bh *blockHeader) BlueWork() *big.Int {
	return bh.blueWork
}

func (bh *blockHeader) ToImmutable() externalapi.BlockHeader {
	return bh.clone()
}

func (bh *blockHeader) SetPoWValue(powValue *big.Int) {
	bh.isPoWValueCached = true
	bh.powValue = powValue
}

func (bh *blockHeader) SetNonce(nonce uint64) {
	bh.cachedBlockLevel.Store(0)
	bh.computedPoWValue.Store(nil)
	bh.isPoWValueCached = false
	bh.nonce = nonce
}

func (bh *blockHeader) SetTimeInMilliseconds(timeInMilliseconds int64) {
	bh.cachedBlockLevel.Store(0)
	bh.computedPoWValue.Store(nil)
	bh.isPoWValueCached = false
	bh.timeInMilliseconds = timeInMilliseconds
}

func (bh *blockHeader) SetHashMerkleRoot(hashMerkleRoot *externalapi.DomainHash) {
	bh.cachedBlockLevel.Store(0)
	bh.computedPoWValue.Store(nil)
	bh.isPoWValueCached = false
	bh.hashMerkleRoot = hashMerkleRoot
}

func (bh *blockHeader) Version() uint16 {
	return bh.version
}

func (bh *blockHeader) Parents() []externalapi.BlockLevelParents {
	return bh.parents
}

func (bh *blockHeader) DirectParents() externalapi.BlockLevelParents {
	if len(bh.parents) == 0 {
		return externalapi.BlockLevelParents{}
	}

	return bh.parents[0]
}

func (bh *blockHeader) HashMerkleRoot() *externalapi.DomainHash {
	return bh.hashMerkleRoot
}

func (bh *blockHeader) AcceptedIDMerkleRoot() *externalapi.DomainHash {
	return bh.acceptedIDMerkleRoot
}

func (bh *blockHeader) UTXOCommitment() *externalapi.DomainHash {
	return bh.utxoCommitment
}

func (bh *blockHeader) TimeInMilliseconds() int64 {
	return bh.timeInMilliseconds
}

func (bh *blockHeader) Bits() uint32 {
	return bh.bits
}

func (bh *blockHeader) Nonce() uint64 {
	return bh.nonce
}

func (bh *blockHeader) Equal(other externalapi.BlockHeader) bool {
	if bh == nil || other == nil {
		return bh == other
	}

	// If only the underlying value of other is nil it'll
	// make `other == nil` return false, so we check it
	// explicitly.
	downcastedOther := other.(*blockHeader)
	if bh == nil || downcastedOther == nil {
		return bh == downcastedOther
	}

	if bh.version != other.Version() {
		return false
	}

	if !externalapi.ParentsEqual(bh.parents, other.Parents()) {
		return false
	}

	if !bh.hashMerkleRoot.Equal(other.HashMerkleRoot()) {
		return false
	}

	if !bh.acceptedIDMerkleRoot.Equal(other.AcceptedIDMerkleRoot()) {
		return false
	}

	if !bh.utxoCommitment.Equal(other.UTXOCommitment()) {
		return false
	}

	if bh.timeInMilliseconds != other.TimeInMilliseconds() {
		return false
	}

	if bh.bits != other.Bits() {
		return false
	}

	if bh.nonce != other.Nonce() {
		return false
	}

	if bh.daaScore != other.DAAScore() {
		return false
	}

	if bh.blueScore != other.BlueScore() {
		return false
	}

	if bh.blueWork.Cmp(other.BlueWork()) != 0 {
		return false
	}

	if !bh.pruningPoint.Equal(other.PruningPoint()) {
		return false
	}

	return true
}

func (bh *blockHeader) clone() *blockHeader {
	return &blockHeader{
		version:              bh.version,
		parents:              externalapi.CloneParents(bh.parents),
		hashMerkleRoot:       bh.hashMerkleRoot,
		acceptedIDMerkleRoot: bh.acceptedIDMerkleRoot,
		utxoCommitment:       bh.utxoCommitment,
		timeInMilliseconds:   bh.timeInMilliseconds,
		bits:                 bh.bits,
		nonce:                bh.nonce,
		daaScore:             bh.daaScore,
		blueScore:            bh.blueScore,
		blueWork:             bh.blueWork,
		pruningPoint:         bh.pruningPoint,
	}
}

func (bh *blockHeader) ToMutable() externalapi.MutableBlockHeader {
	return bh.clone()
}

// packBlockLevel returns the value of cachedBlockLevel for a level. It is never zero.
func packBlockLevel(blockLevel, maxBlockLevel int) int64 {
	return (int64(maxBlockLevel)+1)<<32 | int64(blockLevel)
}

func (bh *blockHeader) BlockLevel(maxBlockLevel int) int {
	// The maximum is part of the key: networks with different ones can share a header in one process, as
	// tests share the genesis block.
	if cached := bh.cachedBlockLevel.Load(); cached>>32 == int64(maxBlockLevel)+1 {
		return int(uint32(cached))
	}

	var blockLevel int
	switch {
	case bh.isPoWValueCached:
		blockLevel = pow.BlockLevelFromValue(bh.powValue, maxBlockLevel)
	case len(bh.DirectParents()) == 0:
		blockLevel = pow.BlockLevel(bh, maxBlockLevel)
	default:
		powValue := pow.ProofOfWorkValue(bh)
		bh.computedPoWValue.Store(powValue)
		blockLevel = pow.BlockLevelFromValue(powValue, maxBlockLevel)
	}
	// Concurrent callers may both compute the level; they get the same value,
	// so the last store winning is harmless.
	bh.cachedBlockLevel.Store(packBlockLevel(blockLevel, maxBlockLevel))

	return blockLevel
}

// ComputedPoWValue returns a copy of the proof-of-work value BlockLevel computed from this header's
// fields, or nil if BlockLevel has not computed one.
func (bh *blockHeader) ComputedPoWValue() *big.Int {
	powValue := bh.computedPoWValue.Load()
	if powValue == nil {
		return nil
	}
	return new(big.Int).Set(powValue)
}

// NewImmutableBlockHeader returns a new immutable header
func NewImmutableBlockHeader(
	version uint16,
	parents []externalapi.BlockLevelParents,
	hashMerkleRoot *externalapi.DomainHash,
	acceptedIDMerkleRoot *externalapi.DomainHash,
	utxoCommitment *externalapi.DomainHash,
	timeInMilliseconds int64,
	bits uint32,
	nonce uint64,
	daaScore uint64,
	blueScore uint64,
	blueWork *big.Int,
	pruningPoint *externalapi.DomainHash,
) externalapi.BlockHeader {
	return &blockHeader{
		version:              version,
		parents:              parents,
		hashMerkleRoot:       hashMerkleRoot,
		acceptedIDMerkleRoot: acceptedIDMerkleRoot,
		utxoCommitment:       utxoCommitment,
		timeInMilliseconds:   timeInMilliseconds,
		bits:                 bits,
		nonce:                nonce,
		daaScore:             daaScore,
		blueScore:            blueScore,
		blueWork:             blueWork,
		pruningPoint:         pruningPoint,
	}
}
