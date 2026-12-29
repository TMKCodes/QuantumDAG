package mempool

import (
	"math"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/mempool/model"
	"github.com/QuantumDAG/QDAG/v2/util/random"
)

// selectionAlpha is how strongly transaction selection prefers a high fee rate: a transaction is drawn
// with a probability proportional to its fee rate to this power. A smaller value is more uniform. Some
// randomness is wanted, because miners that all picked the same transactions would fill parallel blocks
// with duplicates.
const selectionAlpha = 3

// blockCandidates holds the pool's ready transactions - those with no parent in the pool - so that a
// block's transactions can be drawn from them at random, weighted by fee rate.
//
// A template is built for nearly every block, ten times a second. Each build used to walk the whole pool,
// under the mempool lock, to describe and weigh every ready transaction before drawing the few hundred that
// fit: with 10,000 transactions waiting that was most of the build, and it grew with every transaction
// more. So the slower blocks took transactions out, the slower the next template was. The weights are
// kept here instead, updated as transactions come and go, in a tree of sums that makes a draw, an
// addition and a removal logarithmic in the number of candidates.
type blockCandidates struct {
	// mtx makes draws safe under the mempool read lock: a draw changes sums while it runs.
	mtx          sync.Mutex
	transactions []*model.MempoolTransaction
	positions    map[externalapi.DomainTransactionID]int
	// sums is a complete binary tree of len(sums)/2 leaves. Leaf i, at len(sums)/2+i, is the weight of
	// transactions[i], or 0 past the last one. Any other node is the sum of its two children. A node is
	// always computed from its children, never adjusted by a difference, so rounding errors don't add up.
	sums []float64
}

func newBlockCandidates() *blockCandidates {
	return &blockCandidates{
		positions: make(map[externalapi.DomainTransactionID]int),
		sums:      make([]float64, 2),
	}
}

// add makes transaction a candidate. Its fee and mass must be populated.
func (bc *blockCandidates) add(transaction *model.MempoolTransaction) {
	domainTransaction := transaction.Transaction()
	if !subnetworks.IsBuiltInOrNative(domainTransaction.SubnetworkID) || isUnpaidExtraOutputSpam(domainTransaction) {
		log.Debugf("Transaction %s is not offered for block templates", transaction.TransactionID())
		return
	}

	bc.mtx.Lock()
	defer bc.mtx.Unlock()

	position, ok := bc.positions[*transaction.TransactionID()]
	if ok {
		bc.transactions[position] = transaction
	} else {
		position = len(bc.transactions)
		bc.transactions = append(bc.transactions, transaction)
		bc.positions[*transaction.TransactionID()] = position
		if position == len(bc.sums)/2 {
			bc.grow()
		}
	}
	feeRate := float64(domainTransaction.LoadFee()) / float64(domainTransaction.LoadMass())
	bc.setWeight(position, math.Pow(feeRate, selectionAlpha))
}

// remove takes a transaction out of the candidates, if it is one.
func (bc *blockCandidates) remove(transactionID *externalapi.DomainTransactionID) {
	bc.mtx.Lock()
	defer bc.mtx.Unlock()

	position, ok := bc.positions[*transactionID]
	if !ok {
		return
	}
	delete(bc.positions, *transactionID)

	// The last candidate takes the free position.
	last := len(bc.transactions) - 1
	if position != last {
		moved := bc.transactions[last]
		bc.transactions[position] = moved
		bc.positions[*moved.TransactionID()] = position
		bc.setWeight(position, bc.sums[len(bc.sums)/2+last])
	}
	bc.setWeight(last, 0)
	bc.transactions[last] = nil
	bc.transactions = bc.transactions[:last]
}

// draw returns transactions for one block, each drawn from the candidates not drawn yet with a probability
// proportional to its weight. It stops at the first one that does not fit in maxMass, or when none is left.
func (bc *blockCandidates) draw(maxMass uint64) ([]*model.MempoolTransaction, error) {
	bc.mtx.Lock()
	defer bc.mtx.Unlock()

	type drawnWeight struct {
		position int
		weight   float64
	}
	var drawn []drawnWeight
	// A drawn candidate has no weight for the rest of this draw, so it cannot be drawn twice.
	defer func() {
		for _, candidate := range drawn {
			bc.setWeight(candidate.position, candidate.weight)
		}
	}()

	var transactions []*model.MempoolTransaction
	totalMass := uint64(0)
	for bc.sums[1] > 0 {
		randomUint64, err := random.Uint64()
		if err != nil {
			return nil, err
		}
		position := bc.find(float64(randomUint64) / float64(math.MaxUint64) * bc.sums[1])
		transaction := bc.transactions[position]
		mass := transaction.Transaction().LoadMass()
		if mass > maxMass-totalMass {
			break
		}
		totalMass += mass
		transactions = append(transactions, transaction)
		drawn = append(drawn, drawnWeight{position, bc.sums[len(bc.sums)/2+position]})
		bc.setWeight(position, 0)
	}
	return transactions, nil
}

// find returns the position of the candidate whose range holds target, when the candidates' weights are
// laid end to end from 0. The sum of all weights must be positive. A candidate without weight is never
// returned, whatever rounding does to target.
func (bc *blockCandidates) find(target float64) int {
	node := 1
	for node < len(bc.sums)/2 {
		left, right := 2*node, 2*node+1
		if bc.sums[right] == 0 || (target < bc.sums[left] && bc.sums[left] > 0) {
			node = left
			continue
		}
		target -= bc.sums[left]
		node = right
	}
	return node - len(bc.sums)/2
}

func (bc *blockCandidates) setWeight(position int, weight float64) {
	node := len(bc.sums)/2 + position
	bc.sums[node] = weight
	for node > 1 {
		node /= 2
		bc.sums[node] = bc.sums[2*node] + bc.sums[2*node+1]
	}
}

// grow doubles the number of leaves.
func (bc *blockCandidates) grow() {
	leaves := bc.sums[len(bc.sums)/2:]
	bc.sums = make([]float64, 4*len(leaves))
	copy(bc.sums[2*len(leaves):], leaves)
	for node := 2*len(leaves) - 1; node > 0; node-- {
		bc.sums[node] = bc.sums[2*node] + bc.sums[2*node+1]
	}
}
