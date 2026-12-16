package difficultymanager

import (
	"math/big"
	"math/rand"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/util/difficulty"
)

// referenceAverageTarget is the per-block big.Int sum averageTarget replaced.
func referenceAverageTarget(window blockWindow) *big.Int {
	averageTarget := new(big.Int)
	targetTmp := new(big.Int)
	for _, block := range window.blocks {
		difficulty.CompactToBigWithDestination(block.bits, targetTmp)
		averageTarget.Add(averageTarget, targetTmp)
	}
	return averageTarget.Div(averageTarget, big.NewInt(int64(len(window.blocks))))
}

// TestAverageTargetMatchesPerBlockSum pins that summing mantissas per exponent gives exactly the
// integer the per-block sum gave, for realistic windows and for adversarial compact values: every
// exponent, the sign bit, and exponents at or below 3, whose mantissa is shifted right.
func TestAverageTargetMatchesPerBlockSum(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	randomBits := func(mode int) uint32 {
		switch mode {
		case 0: // a realistic target: exponent near 0x1d-0x20, positive
			return uint32(0x1c+random.Intn(5))<<24 | uint32(random.Intn(0x7fffff)+1)
		case 1: // any exponent and mantissa, sign bit included
			return random.Uint32()
		default: // small exponents, shifted right
			return uint32(random.Intn(4))<<24 | uint32(random.Intn(0xffffff))
		}
	}
	for iteration := 0; iteration < 300; iteration++ {
		size := 1 + random.Intn(6000)
		mode := iteration % 3
		window := blockWindow{blocks: make([]difficultyBlock, size)}
		for i := range window.blocks {
			window.blocks[i].bits = randomBits(mode)
			if random.Intn(10) == 0 {
				window.blocks[i].bits = randomBits(random.Intn(3))
			}
		}
		got := window.averageTarget()
		want := referenceAverageTarget(window)
		if got.Cmp(want) != 0 {
			t.Fatalf("iteration %d (mode %d, %d blocks): averageTarget %s, per-block sum %s", iteration, mode, size, got, want)
		}
	}
}

func BenchmarkAverageTarget(b *testing.B) {
	window := blockWindow{blocks: make([]difficultyBlock, 5280)}
	for i := range window.blocks {
		window.blocks[i].bits = 0x1e00ffff - uint32(i)
	}
	b.Run("bucketed", func(b *testing.B) {
		for range b.N {
			window.averageTarget()
		}
	})
	b.Run("per-block", func(b *testing.B) {
		for range b.N {
			referenceAverageTarget(window)
		}
	})
}
