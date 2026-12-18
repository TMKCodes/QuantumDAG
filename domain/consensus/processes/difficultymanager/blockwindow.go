package difficultymanager

import (
	"math"
	"math/big"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/util/memory"
)

type difficultyBlock struct {
	timeInMilliseconds int64
	bits               uint32
}

type blockWindow struct {
	buffer            *memory.Block[difficultyBlock]
	blocks            []difficultyBlock
	pairs             []*externalapi.BlockGHOSTDAGDataHashPair
	minTimestamp      int64
	maxTimestamp      int64
	minTimestampIndex int
}

// blockWindow returns a blockWindow of the given size that contains the blocks of startingBlock's past
// with the highest DAA score (see DAGTraversalManager.BlockWindowHeapSlice); the sorting is unspecified.
// If the number of blocks in the past of startingBlock is less then windowSize,
// the window will be padded by genesis blocks to achieve a size of windowSize.
func (dm *difficultyManager) blockWindow(stagingArea *model.StagingArea, startingBlock *externalapi.DomainHash, windowSize int) (blockWindow, error) {
	// QDAG-204: true asks for the trusted DAA window of a block whose selected parent was pruned.
	// Without it the pruning point's window is empty, every block above it inherits the truncation
	// through the slice cache, and a freshly synced node mines at genesis difficulty - 65536.01 on
	// mainnet, about 2000x too easy - until a full window of new blocks accumulates.
	windowPairs, err := dm.dagTraversalManager.BlockWindowHeapSlice(stagingArea, startingBlock, windowSize, true)
	if err != nil {
		return blockWindow{}, err
	}

	buffer, err := memory.Malloc[difficultyBlock](len(windowPairs))
	if err != nil {
		return blockWindow{}, err
	}
	window := blockWindow{
		buffer:            buffer,
		blocks:            buffer.Slice(),
		pairs:             windowPairs,
		minTimestamp:      math.MaxInt64,
		maxTimestamp:      0,
		minTimestampIndex: 0,
	}

	// Each window pair carries its block's timestamp and bits (see sizedUpBlockHeap.tryPushWithGHOSTDAGData).
	// A pair without them is read from the time-bits cache, and the misses from the header store, in one
	// batch.
	var missingIndexes []int
	var missingHashes []*externalapi.DomainHash
	for i, pair := range windowPairs {
		if pair.HasTimeAndBits {
			window.blocks[i] = difficultyBlock{timeInMilliseconds: pair.TimeInMilliseconds, bits: pair.Bits}
			continue
		}
		block, ok := dm.timeBits.get(pair.Hash)
		if !ok {
			missingIndexes = append(missingIndexes, i)
			missingHashes = append(missingHashes, pair.Hash)
			continue
		}
		window.blocks[i] = block
	}
	if len(missingHashes) > 0 {
		headers, err := dm.headerStore.BlockHeaders(dm.databaseContext, stagingArea, missingHashes)
		if err != nil {
			window.free()
			return blockWindow{}, err
		}
		for j, header := range headers {
			hTime, bits := header.TimeAndBits()
			block := difficultyBlock{timeInMilliseconds: hTime, bits: bits}
			window.blocks[missingIndexes[j]] = block
			dm.timeBits.add(missingHashes[j], block)
		}
	}

	for i := range window.blocks {
		hTime := window.blocks[i].timeInMilliseconds
		// Ties on the minimum timestamp go to the block the DAA window ranks lower (DAA score, then
		// hash), so the choice is the same on every node.
		if hTime < window.minTimestamp ||
			(hTime == window.minTimestamp && daaWindowLess(windowPairs[i], windowPairs[window.minTimestampIndex])) {
			window.minTimestamp = hTime
			window.minTimestampIndex = i
		}
		if hTime > window.maxTimestamp {
			window.maxTimestamp = hTime
		}
	}
	return window, nil
}

// daaWindowLess is the DAA window's ranking (see dagtraversalmanager's sizedUpBlockHeap): DAA score, then hash.
func daaWindowLess(a, b *externalapi.BlockGHOSTDAGDataHashPair) bool {
	if a.DAAScore != b.DAAScore {
		return a.DAAScore < b.DAAScore
	}
	return a.Hash.Less(b.Hash)
}

func (window blockWindow) minMaxTimestamps() (minTimestamp, maxTimestamp int64, minIndex int) {
	return window.minTimestamp, window.maxTimestamp, window.minTimestampIndex
}

func (window *blockWindow) remove(n int) {
	window.blocks[n] = window.blocks[len(window.blocks)-1]
	window.blocks = window.blocks[:len(window.blocks)-1]
}

// averageTarget returns the integer mean of the targets of the window's blocks: their exact sum, divided
// by the window length, as difficulty.CompactToBig would give for each block.
//
// A compact target is mantissa << 8*(exponent-3) (or mantissa >> 8*(3-exponent) at exponent 3 or below),
// negated when the sign bit is set. Summing the mantissas of each exponent and sign first and shifting each
// bucket's sum once gives exactly the same integer, since integer addition is associative, while touching
// big.Int once per bucket instead of once per block. A window's blocks share one or two exponents, and a
// bucket's mantissa sum stays below 2^23 times the window size, far within a uint64.
func (window blockWindow) averageTarget() *big.Int {
	averageTarget := new(big.Int)
	if len(window.blocks) == 0 {
		// Matches the division by zero the per-block sum would have reached.
		return averageTarget.Div(averageTarget, big.NewInt(0))
	}

	var positive, negative [256]uint64
	var usedExponents [256]bool
	var smallPositive, smallNegative uint64
	for _, block := range window.blocks {
		mantissa := uint64(block.bits & 0x007fffff)
		isNegative := block.bits&0x00800000 != 0
		exponent := block.bits >> 24
		if exponent <= 3 {
			mantissa >>= 8 * (3 - exponent)
			if isNegative {
				smallNegative += mantissa
			} else {
				smallPositive += mantissa
			}
			continue
		}
		usedExponents[exponent] = true
		if isNegative {
			negative[exponent] += mantissa
		} else {
			positive[exponent] += mantissa
		}
	}

	averageTarget.SetUint64(smallPositive)
	term := new(big.Int)
	averageTarget.Sub(averageTarget, term.SetUint64(smallNegative))
	for exponent := 4; exponent < 256; exponent++ {
		if !usedExponents[exponent] {
			continue
		}
		shift := uint(8 * (exponent - 3))
		averageTarget.Add(averageTarget, term.Lsh(term.SetUint64(positive[exponent]), shift))
		averageTarget.Sub(averageTarget, term.Lsh(term.SetUint64(negative[exponent]), shift))
	}
	return averageTarget.Div(averageTarget, big.NewInt(int64(len(window.blocks))))
}

func (window blockWindow) len() int {
	return len(window.blocks)
}

func (window *blockWindow) free() {
	memory.Free(window.buffer)
	*window = blockWindow{}
}
