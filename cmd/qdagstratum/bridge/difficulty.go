package bridge

import (
	"math"
	"math/big"
)

// diff1Target is the share target of stratum difficulty 1: 2^224 - 1, the value the kaspa and Hoosat
// bridges use, so a difficulty-1 share takes 2^32 hashes on average and miners built for those bridges
// read mining.set_difficulty the same way here.
var diff1Target = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 224), big.NewInt(1))

// maxTarget is the largest possible PoW value. A share target above it accepts every hash.
var maxTarget = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))

// hashesPerDiff1 is the expected number of hashes for one difficulty-1 share.
const hashesPerDiff1 = 1 << 32

// diffToTarget returns the share target of a stratum difficulty.
func diffToTarget(diff float64) *big.Int {
	if !(diff > 0) || math.IsInf(diff, 0) {
		return new(big.Int).Set(maxTarget)
	}
	target := new(big.Float).SetInt(diff1Target)
	target.Quo(target, big.NewFloat(diff))
	result, _ := target.Int(nil)
	if result.Cmp(maxTarget) > 0 {
		return result.Set(maxTarget)
	}
	return result
}

// targetToDiff returns the stratum difficulty of a target.
func targetToDiff(target *big.Int) float64 {
	if target.Sign() <= 0 {
		return math.MaxFloat64
	}
	diff := new(big.Float).SetInt(diff1Target)
	diff.Quo(diff, new(big.Float).SetInt(target))
	result, _ := diff.Float64()
	return result
}
