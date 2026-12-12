package bridge

import (
	"math"
	"time"
)

// Variable difficulty follows the stepped windows of the kaspa and Hoosat bridges: the share rate is
// measured from the last retarget, and the further it has run the tighter the band it must stay in.
// A rate that is too high retargets at once; one that is too low waits for its window to run out, so
// a few slow minutes don't drop the difficulty of a steady miner.
var (
	vardiffWindows    = []time.Duration{time.Minute, 3 * time.Minute, 10 * time.Minute, 30 * time.Minute, time.Hour, 4 * time.Hour}
	vardiffTolerances = []float64{1, 0.5, 0.25, 0.15, 0.1, 0.05, 0.05}
)

const (
	// vardiffMinElapsed keeps a burst of the first few shares from retargeting.
	vardiffMinElapsed = 10 * time.Second
	// A retarget changes the difficulty by at most these factors.
	vardiffMinRatio = 0.1
	vardiffMaxRatio = 4.0
	// minDifficulty is the lowest share difficulty vardiff goes to: 2^32 * 1e-8, about 43 hashes.
	minDifficulty = 1e-8
)

// vardiffState is the share count of one miner since its last retarget.
type vardiffState struct {
	start  time.Time
	shares int
	window int
}

func (v *vardiffState) reset(now time.Time) {
	v.start = now
	v.shares = 0
	v.window = 0
}

// next returns the difficulty the miner should get, and whether it changed. sharesPerMinute is the
// share rate vardiff aims for.
func (v *vardiffState) next(diff, sharesPerMinute float64, now time.Time) (float64, bool) {
	elapsed := now.Sub(v.start)
	if elapsed < vardiffMinElapsed || sharesPerMinute <= 0 {
		return diff, false
	}
	ratio := float64(v.shares) / elapsed.Minutes() / sharesPerMinute
	tolerance := vardiffTolerances[v.window]
	// The lower bound is inclusive so that no shares at all is out of even the first, widest band:
	// a miner started at too high a difficulty gets it lowered after one window, not two.
	outOfBand := ratio > 1+tolerance || ratio <= 1-tolerance

	isLastWindow := v.window == len(vardiffWindows)
	windowDone := isLastWindow || elapsed >= vardiffWindows[v.window]
	if !outOfBand {
		if windowDone && !isLastWindow {
			v.window++
		}
		return diff, false
	}
	if ratio < 1 && !windowDone {
		return diff, false
	}

	ratio = math.Min(math.Max(ratio, vardiffMinRatio), vardiffMaxRatio)
	newDiff := math.Max(diff*ratio, minDifficulty)
	v.reset(now)
	return newDiff, newDiff != diff
}
