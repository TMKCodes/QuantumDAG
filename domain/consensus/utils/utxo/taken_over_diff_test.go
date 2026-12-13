package utxo

import (
	"math/rand"
	"testing"
)

// TestTakenOverDiffMatchesClone pins that a diff made by TakeOverRecordingChanges and then changed the
// ways virtual resolution changes one answers exactly as a clone of the same base would:
// TakenOverBase rebuilds the base, DiffFromTakenOverBase is base.DiffFrom(changed) and
// DiffToTakenOverBase is changed.DiffFrom(base), errors included. It also pins that the base can no
// longer be read once taken over, and that taking over the changed diff again chains.
func TestTakenOverDiffMatchesClone(t *testing.T) {
	const cases = 20000
	errorCases, nonEmptyCases := 0, 0
	for seed := int64(0); seed < cases; seed++ {
		random := rand.New(rand.NewSource(seed))
		base, virtualCoins := randomBaseDiff(random)
		reference := base.CloneMutable().ToImmutable()

		changing, err := TakeOverRecordingChanges(base)
		if err != nil {
			t.Fatalf("seed %d: TakeOverRecordingChanges: %+v", seed, err)
		}
		mustPanic(t, seed, "reading the taken-over base", func() { base.ToAdd() })
		mutateLikeResolution(random, changing.(*mutableUTXODiff), reference, virtualCoins)
		changed := changing.ToImmutable()

		rebuilt, err := TakenOverBase(changed)
		if err != nil {
			t.Fatalf("seed %d: TakenOverBase: %+v", seed, err)
		}
		if !rebuilt.Equal(reference) {
			t.Fatalf("seed %d: rebuilt base differs\nrebuilt:   %s\nreference: %s", seed, rebuilt, reference)
		}

		full, fullErr := reference.DiffFrom(changed)
		fast, ok, fastErr := DiffFromTakenOverBase(changed)
		if !ok {
			t.Fatalf("seed %d: DiffFromTakenOverBase did not recognise a taken-over diff", seed)
		}
		reverseFull, reverseFullErr := changed.DiffFrom(reference)
		reverseFast, ok, reverseFastErr := DiffToTakenOverBase(changed)
		if !ok {
			t.Fatalf("seed %d: DiffToTakenOverBase did not recognise a taken-over diff", seed)
		}
		if (fullErr == nil) != (fastErr == nil) || (reverseFullErr == nil) != (reverseFastErr == nil) {
			t.Fatalf("seed %d: DiffFrom errors %v / %v, from the taken-over state %v / %v",
				seed, fullErr, reverseFullErr, fastErr, reverseFastErr)
		}
		if fullErr != nil {
			errorCases++
		} else {
			if full.ToAdd().Len()+full.ToRemove().Len() > 0 {
				nonEmptyCases++
			}
			if !fast.Equal(full) {
				t.Fatalf("seed %d: diffs differ\nDiffFrom:              %s\nDiffFromTakenOverBase: %s",
					seed, full, fast)
			}
		}
		if reverseFullErr == nil && !reverseFast.Equal(reverseFull) {
			t.Fatalf("seed %d: reverse diffs differ\nDiffFrom:            %s\nDiffToTakenOverBase: %s",
				seed, reverseFull, reverseFast)
		}

		// The next block's past takes this one over in turn.
		changedCopy := changed.CloneMutable().ToImmutable()
		next, err := TakeOverRecordingChanges(changed)
		if err != nil {
			t.Fatalf("seed %d: taking over a taken-over diff: %+v", seed, err)
		}
		mustPanic(t, seed, "reading the taken-over diff", func() { changed.ToRemove() })
		if _, _, err := DiffFromTakenOverBase(changed); err == nil {
			t.Fatalf("seed %d: DiffFromTakenOverBase read a diff that was taken over", seed)
		}
		nextBase, err := TakenOverBase(next.ToImmutable())
		if err != nil {
			t.Fatalf("seed %d: TakenOverBase of an unchanged take-over: %+v", seed, err)
		}
		if !nextBase.Equal(changedCopy) {
			t.Fatalf("seed %d: an unchanged take-over does not rebuild the diff it took over", seed)
		}
	}
	t.Logf("%d cases: %d errors in both, %d non-empty diffs", cases, errorCases, nonEmptyCases)
	if errorCases == 0 || nonEmptyCases < cases/2 {
		t.Fatalf("the cases do not exercise enough: %d errors, %d non-empty diffs", errorCases, nonEmptyCases)
	}
}

func mustPanic(t *testing.T, seed int64, what string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatalf("seed %d: %s did not panic", seed, what)
		}
	}()
	f()
}
