package ghostdagmanager

import (
	"crypto/sha256"
	"sort"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// chainParentMemoKey identifies a set of chain-parent candidates, in any order.
type chainParentMemoKey [sha256.Size]byte

func newChainParentMemoKey(candidates []*externalapi.DomainHash) chainParentMemoKey {
	sorted := make([]*externalapi.DomainHash, len(candidates))
	copy(sorted, candidates)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Less(sorted[j]) })

	hasher := sha256.New()
	for _, candidate := range sorted {
		hasher.Write(candidate.ByteSlice())
	}
	var key chainParentMemoKey
	hasher.Sum(key[:0])
	return key
}

type chainParentChoice struct {
	chainParent *externalapi.DomainHash
	rank        int
}

// chainParentMemoShard remembers, for one staging area, the chain parent DAGKnight chose among each set of
// candidates it was asked about.
//
// One block insertion asks the same question many times: header validation colors the block over its parents,
// the headers selected tip and the block's status resolution compare the block with the previous tip, and
// virtual resolution compares the tips again while picking virtual's parents and then colors virtual over
// the parents it picked. On a simulated 10 BPS DAG, 64% of the multi-candidate calls repeated a set already
// ranked in the same staging area, and DAGKnight took about a quarter of block insertion.
//
// The memo lives in the staging area and goes when it does, so an answer is only ever reused for the exact view
// of the DAG it was computed from. It is not carried across staging areas: committed GHOSTDAG data is not
// immutable here - adopting trusted data during pruning-point IBD replaces a header-only block's - so an answer
// kept past its staging area could outlive the data it was computed from.
type chainParentMemoShard struct {
	mutex   sync.Mutex
	choices map[chainParentMemoKey]chainParentChoice
}

// Commit writes nothing: the memo is not state, only answers derived from it.
func (*chainParentMemoShard) Commit(model.DBTransaction) error {
	return nil
}

func (gm *ghostdagManager) chainParentMemo(stagingArea *model.StagingArea) *chainParentMemoShard {
	return stagingArea.GetOrCreateShard(gm.chainParentMemoShardID, func() model.StagingShard {
		return &chainParentMemoShard{choices: make(map[chainParentMemoKey]chainParentChoice)}
	}).(*chainParentMemoShard)
}

func (s *chainParentMemoShard) get(key chainParentMemoKey) (chainParentChoice, bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	choice, ok := s.choices[key]
	return choice, ok
}

func (s *chainParentMemoShard) put(key chainParentMemoKey, choice chainParentChoice) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.choices[key] = choice
}
