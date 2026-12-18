package pow

import (
	"math/big"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/hashes"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/serialization"
	"github.com/QuantumDAG/QDAG/v2/util/difficulty"

	"github.com/pkg/errors"
)

// State is an intermediate data structure with pre-computed values to speed up mining.
type State struct {
	mat        floatMatrix
	Timestamp  int64
	Nonce      uint64
	Target     big.Int
	PrevHeader externalapi.DomainHash
}

// NewState creates a new state with pre-computed values to speed up mining
// It takes the target from the Bits field
func NewState(header externalapi.MutableBlockHeader) *State {
	state := new(State)
	state.init(header)
	return state
}

// init sets state up for header, as NewState does. It fills the State in place: the matrix is 32 KiB,
// and building it elsewhere to copy in doubled what every proof-of-work evaluation allocated.
func (state *State) init(header externalapi.MutableBlockHeader) {
	target := difficulty.CompactToBig(header.Bits())
	// Zero out the time and nonce.
	timestamp, nonce := header.TimeInMilliseconds(), header.Nonce()
	header.SetTimeInMilliseconds(0)
	header.SetNonce(0)
	prevHeader := consensushashing.HeaderHash(header.ToImmutable())
	header.SetTimeInMilliseconds(timestamp)
	header.SetNonce(nonce)
	state.Target = *target
	state.PrevHeader = *prevHeader
	state.mat.generate(prevHeader)
	state.Timestamp = timestamp
	state.Nonce = nonce
}

// CalculateProofOfWorkValue computes the HoohashV2 proof-of-work value of the state's header and
// nonce, as a number and as the hash it was read from. HoohashV2 is the proof of work of every block
// version.
func (state *State) CalculateProofOfWorkValue() (*big.Int, *externalapi.DomainHash) {
	// PRE_POW_HASH || TIME || 32 zero byte padding || NONCE
	powHash := hashes.WithBlake3HashWriter(func(writer hashes.HashWriter) {
		writer.InfallibleWrite(state.PrevHeader.ByteSlice())
		err := serialization.WriteElement(writer, state.Timestamp)
		if err != nil {
			panic(errors.Wrap(err, "this should never happen. Hash digest should never return an error"))
		}
		zeroes := [32]byte{}
		writer.InfallibleWrite(zeroes[:])
		err = serialization.WriteElement(writer, state.Nonce)
		if err != nil {
			panic(errors.Wrap(err, "this should never happen. Hash digest should never return an error"))
		}
	})
	multiplied := state.mat.HoohashMatrixMultiplication(powHash, state.Nonce)
	return toBig(multiplied), multiplied
}

// IncrementNonce the nonce in State by 1
func (state *State) IncrementNonce() {
	state.Nonce++
}

// CheckProofOfWork check's if the block has a valid PoW according to the provided target
// it does not check if the difficulty itself is valid or less than the maximum for the appropriate network.
//
// Unless powSkip is set, the block must also carry its proof-of-work hash (block.PoWHash), and it must
// equal the one computed here.
func (state *State) CheckProofOfWork(block *externalapi.DomainBlock, powSkip bool) (bool, *big.Int) {
	powNum, _ := state.CalculateProofOfWorkValue()
	return CheckProofOfWorkValue(powNum, &state.Target, block, powSkip), powNum
}

// CheckProofOfWorkValue is CheckProofOfWork for a proof-of-work value already computed from the block's
// header, as ProofOfWorkValue gives it, against target.
func CheckProofOfWorkValue(powNum *big.Int, target *big.Int, block *externalapi.DomainBlock, powSkip bool) bool {
	if powSkip {
		return powNum.Cmp(target) <= 0
	}
	powHash, err := externalapi.NewDomainHashFromString(block.PoWHash)
	if err != nil {
		return false
	}
	if !powHash.Equal(new(externalapi.DomainHash)) {
		submittedPowNum := toBig(powHash)
		if submittedPowNum.Cmp(powNum) == 0 {
			return powNum.Cmp(target) <= 0
		}
	}
	return false
}

// CheckProofOfWorkByBits check's if the block has a valid PoW according to its Bits field
// it does not check if the difficulty itself is valid or less than the maximum for the appropriate network
func CheckProofOfWorkByBits(header externalapi.MutableBlockHeader, block *externalapi.DomainBlock, powSkip bool) bool {
	valid, _ := NewState(header).CheckProofOfWork(block, powSkip)
	return valid
}

// ToBig converts a externalapi.DomainHash into a big.Int treated as a little endian string.
func toBig(hash *externalapi.DomainHash) *big.Int {
	// We treat the Hash as little-endian for PoW purposes, but the big package wants the bytes in big-endian, so reverse them.
	buf := hash.ByteSlice()
	blen := len(buf)
	for i := 0; i < blen/2; i++ {
		buf[i], buf[blen-1-i] = buf[blen-1-i], buf[i]
	}

	return new(big.Int).SetBytes(buf)
}

// BlockLevel returns the block level of the given header.
func BlockLevel(header externalapi.BlockHeader, maxBlockLevel int) int {
	// Genesis is defined to be the root of all blocks at all levels, so we define it to be the maximal
	// block level.
	if len(header.DirectParents()) == 0 {
		return maxBlockLevel
	}

	return BlockLevelFromValue(ProofOfWorkValue(header), maxBlockLevel)
}

// ProofOfWorkValue returns the HoohashV2 proof-of-work value of header, as CheckProofOfWork computes it.
func ProofOfWorkValue(header externalapi.BlockHeader) *big.Int {
	// A State on the stack: BlockLevel computes this for every header, and the State is 32 KiB.
	var state State
	state.init(header.ToMutable())
	proofOfWorkValue, _ := state.CalculateProofOfWorkValue()
	return proofOfWorkValue
}

func BlockLevelFromValue(powNum *big.Int, maxBlockLevel int) int {
	if powNum == nil {
		return maxBlockLevel
	}
	return max(maxBlockLevel-powNum.BitLen(), 0)
}
