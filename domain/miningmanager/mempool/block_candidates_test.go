package mempool

import (
	"encoding/binary"
	"math"
	"math/rand"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensusreference"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/mempool/model"
)

func candidateTestTransaction(id uint64, fee, mass uint64) *model.MempoolTransaction {
	transaction := &externalapi.DomainTransaction{Payload: binary.LittleEndian.AppendUint64(nil, id)}
	transaction.StoreFee(fee)
	transaction.StoreMass(mass)
	return model.NewMempoolTransaction(transaction, model.IDToTransactionMap{}, false, 0)
}

func requireDraw(t *testing.T, candidates *blockCandidates, maxMass uint64) []*model.MempoolTransaction {
	t.Helper()
	drawn, err := candidates.draw(maxMass)
	if err != nil {
		t.Fatalf("draw: %+v", err)
	}
	return drawn
}

// TestBlockCandidatesFollowAdditionsAndRemovals adds and removes transactions at random and checks that an
// unlimited draw always returns exactly the present ones, each once, and that a draw leaves the weights as
// they were.
func TestBlockCandidatesFollowAdditionsAndRemovals(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	candidates := newBlockCandidates()
	present := map[*model.MempoolTransaction]struct{}{}
	nextID := uint64(0)
	for step := range 3000 {
		if len(present) == 0 || rng.Intn(100) < 55 {
			// Fee rates over many orders of magnitude, so that cubed weights strain the sums' precision.
			transaction := candidateTestTransaction(nextID, 1+uint64(math.Pow(10, rng.Float64()*15)), 1000)
			nextID++
			candidates.add(transaction)
			present[transaction] = struct{}{}
		} else {
			for transaction := range present {
				candidates.remove(transaction.TransactionID())
				candidates.remove(transaction.TransactionID()) // A second removal changes nothing.
				delete(present, transaction)
				break
			}
		}
		if step%50 != 0 {
			continue
		}

		sumsBefore := append([]float64(nil), candidates.sums...)
		drawn := requireDraw(t, candidates, math.MaxUint64)
		seen := map[*model.MempoolTransaction]struct{}{}
		for _, transaction := range drawn {
			if _, ok := present[transaction]; !ok {
				t.Fatalf("step %d: drew a transaction that is not a candidate", step)
			}
			seen[transaction] = struct{}{}
		}
		if len(seen) != len(drawn) || len(seen) != len(present) {
			t.Fatalf("step %d: drew %d transactions, %d distinct, want each of the %d candidates once",
				step, len(drawn), len(seen), len(present))
		}
		for i := range sumsBefore {
			if candidates.sums[i] != sumsBefore[i] {
				t.Fatalf("step %d: the draw changed node %d from %g to %g", step, i, sumsBefore[i], candidates.sums[i])
			}
		}
	}
}

// TestBlockCandidatesDrawPrefersHighFeeRates pins the odds: a transaction is drawn first with a probability
// proportional to its fee rate cubed.
func TestBlockCandidatesDrawPrefersHighFeeRates(t *testing.T) {
	candidates := newBlockCandidates()
	low, high := candidateTestTransaction(1, 1000, 1000), candidateTestTransaction(2, 2000, 1000)
	candidates.add(low)
	candidates.add(high)

	const draws = 20_000
	highFirst := 0
	for range draws {
		drawn := requireDraw(t, candidates, 1000)
		if len(drawn) != 1 {
			t.Fatalf("drew %d transactions into a block that fits one", len(drawn))
		}
		if drawn[0] == high {
			highFirst++
		}
	}
	// 8 to 1. The standard deviation is about 0.0022.
	if got, want := float64(highFirst)/draws, 8.0/9; math.Abs(got-want) > 0.015 {
		t.Fatalf("the transaction with twice the fee rate was drawn first in %.4f of the draws, want about %.4f", got, want)
	}
}

// TestBlockCandidatesDrawStopsAtMaxMass pins that a block's transactions never exceed its mass limit and fill it
// when enough of them wait.
func TestBlockCandidatesDrawStopsAtMaxMass(t *testing.T) {
	candidates := newBlockCandidates()
	for i := range 1000 {
		candidates.add(candidateTestTransaction(uint64(i), 1000+uint64(i), 1624))
	}
	if drawn := requireDraw(t, candidates, 700_000); len(drawn) != 700_000/1624 {
		t.Fatalf("drew %d transactions, want %d", len(drawn), 700_000/1624)
	}
}

// TestChildBecomesABlockCandidateWithoutItsParent pins that a transaction with a parent in the pool is no block
// candidate until the parent leaves the pool without it, as when a block takes the parent.
func TestChildBecomesABlockCandidateWithoutItsParent(t *testing.T) {
	mp := New(&Config{}, consensusreference.ConsensusReference{}).(*mempool)
	parent := candidateTestTransaction(1, 1000, 1000)
	child := candidateTestTransaction(2, 1000, 1000)
	child.ParentTransactionsInPool()[*parent.TransactionID()] = parent
	for _, transaction := range []*model.MempoolTransaction{parent, child} {
		if err := mp.transactionsPool.addMempoolTransaction(transaction); err != nil {
			t.Fatalf("addMempoolTransaction: %+v", err)
		}
	}

	if drawn := requireDraw(t, mp.transactionsPool.candidates, math.MaxUint64); len(drawn) != 1 || drawn[0] != parent {
		t.Fatalf("drew %d transactions, want only the parent", len(drawn))
	}
	if err := mp.removeTransaction(parent.TransactionID(), false); err != nil {
		t.Fatalf("removeTransaction: %+v", err)
	}
	if drawn := requireDraw(t, mp.transactionsPool.candidates, math.MaxUint64); len(drawn) != 1 || drawn[0] != child {
		t.Fatalf("drew %d transactions, want only the child", len(drawn))
	}
}

// TestHighPriorityTransactionsParentsFirst pins the order revalidation uses, with a diamond among the
// transactions.
func TestHighPriorityTransactionsParentsFirst(t *testing.T) {
	mp := New(&Config{}, consensusreference.ConsensusReference{}).(*mempool)
	spend := func(id uint64, parents ...*model.MempoolTransaction) *model.MempoolTransaction {
		transaction := candidateTestTransaction(id, 1000, 1000)
		for _, parent := range parents {
			transaction.Transaction().Inputs = append(transaction.Transaction().Inputs, &externalapi.DomainTransactionInput{
				PreviousOutpoint: externalapi.DomainOutpoint{TransactionID: *parent.TransactionID(), Index: uint32(id)},
			})
		}
		mp.transactionsPool.highPriorityTransactions[*transaction.TransactionID()] = transaction
		return transaction
	}
	root := spend(1)
	left, right := spend(2, root), spend(3, root)
	bottom := spend(4, left, right, root)
	spend(5)

	for range 20 { // The pool is a map, so the order varies.
		position := map[*model.MempoolTransaction]int{}
		ordered := mp.highPriorityTransactionsParentsFirst(math.MaxInt)
		for i, transaction := range ordered {
			position[transaction] = i
		}
		if len(ordered) != 5 || len(position) != 5 {
			t.Fatalf("got %d transactions, %d distinct, want 5", len(ordered), len(position))
		}
		if position[root] > position[left] || position[root] > position[right] ||
			position[left] > position[bottom] || position[right] > position[bottom] {
			t.Fatalf("a transaction comes before one it spends from: %v", position)
		}
	}
}

// TestHighPriorityTransactionsLimit pins that a revalidation pass over a long queue is bounded, that it still has every
// transaction's parents, and that repeated passes reach every transaction.
func TestHighPriorityTransactionsLimit(t *testing.T) {
	const chains, limit = 100, 10
	mp := New(&Config{}, consensusreference.ConsensusReference{}).(*mempool)
	for i := range uint64(chains) {
		parent, child := candidateTestTransaction(2*i+1, 1000, 1000), candidateTestTransaction(2*i+2, 1000, 1000)
		child.Transaction().Inputs = append(child.Transaction().Inputs, &externalapi.DomainTransactionInput{
			PreviousOutpoint: externalapi.DomainOutpoint{TransactionID: *parent.TransactionID(), Index: uint32(i)},
		})
		for _, transaction := range []*model.MempoolTransaction{parent, child} {
			mp.transactionsPool.highPriorityTransactions[*transaction.TransactionID()] = transaction
		}
	}

	reached := map[externalapi.DomainTransactionID]struct{}{}
	for range 5000 {
		ordered := mp.highPriorityTransactionsParentsFirst(limit)
		if len(ordered) < limit || len(ordered) > limit+1 { // The last one can bring its parent.
			t.Fatalf("got %d transactions, want %d or one more", len(ordered), limit)
		}
		inPass := map[externalapi.DomainTransactionID]struct{}{}
		for _, transaction := range ordered {
			for _, input := range transaction.Transaction().Inputs {
				parentID := input.PreviousOutpoint.TransactionID
				_, isInPool := mp.transactionsPool.highPriorityTransactions[parentID]
				if _, ok := inPass[parentID]; isInPool && !ok {
					t.Fatal("a transaction comes without the one it spends from before it")
				}
			}
			inPass[*transaction.TransactionID()] = struct{}{}
			reached[*transaction.TransactionID()] = struct{}{}
		}
	}
	if len(reached) != 2*chains {
		t.Fatalf("the passes reached %d transactions, want all %d", len(reached), 2*chains)
	}
}
