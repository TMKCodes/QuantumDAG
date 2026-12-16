package secp256k1

import (
	"math/rand"
	"testing"
)

func TestSumMulGroupsMatchChainedAddMul(t *testing.T) {
	rng := rand.New(rand.NewSource(1))

	for i := 0; i < 10000; i++ {
		values := [8]uint64{}
		if i == 0 {
			for j := range values {
				values[j] = ^uint64(0)
			}
		} else {
			for j := range values {
				values[j] = rng.Uint64()
			}
		}

		got2 := sumMul2(values[0], values[1], values[2], values[3])
		want2 := mulU128(values[0], values[1]).addMul(values[2], values[3])
		if got2 != want2 {
			t.Fatalf("sumMul2 mismatch at iteration %d: got %#v, want %#v", i, got2, want2)
		}

		got3 := sumMul3(values[0], values[1], values[2], values[3],
			values[4], values[5])
		want3 := want2.addMul(values[4], values[5])
		if got3 != want3 {
			t.Fatalf("sumMul3 mismatch at iteration %d: got %#v, want %#v", i, got3, want3)
		}

		got4 := sumMul4(values[0], values[1], values[2], values[3],
			values[4], values[5], values[6], values[7])
		want4 := want3.addMul(values[6], values[7])
		if got4 != want4 {
			t.Fatalf("sumMul4 mismatch at iteration %d: got %#v, want %#v", i, got4, want4)
		}

	}
}
