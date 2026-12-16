// Package windowmemo remembers values computed from a block's DAA-ranked block window (its required
// difficulty, its past median time), keyed by what determines that window.
//
// The window of a block without a trusted DAA window of its own is a function of its GHOSTDAG selected
// parent and its merge set alone: dagtraversalmanager's calculateBlockWindowHeap starts from the selected
// parent's window (cached, or walked down the selected chain, which the selected parent fixes) and pushes
// the merge set into it. So two blocks with the same selected parent and the same blue and red merge sets
// have the same window, whatever their hashes - virtual, the prospective block of a block template, and
// the next block built on virtual's parents all share one. A node used to compute that window once for
// each of them, scanning every window block under the consensus lock.
//
// Callers must not use the memo for a block that has a trusted DAA window (see
// DAGTraversalManager.HasTrustedDAAWindow): its window comes from that store, not from its merge set.
package windowmemo

import (
	"encoding/binary"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// Memo maps window keys to values. It is safe for concurrent use and bounded in two generations: lookups
// check the current one and then the previous one, promoting a hit, and when the current generation is
// full it becomes the previous one and the oldest is dropped.
type Memo[V any] struct {
	lock     sync.Mutex
	current  map[string]V
	previous map[string]V
	capacity int
}

// New returns a memo holding at least capacity and at most twice capacity entries.
func New[V any](capacity int) *Memo[V] {
	return &Memo[V]{
		current:  make(map[string]V, capacity),
		capacity: capacity,
	}
}

// Key is the selected parent, then the blue and the red merge sets, each preceded by its length so the
// split between them is part of the key. It holds the hashes themselves, not a digest of them, so two
// different merge sets can never share an entry.
func Key(ghostdagData *externalapi.BlockGHOSTDAGData) string {
	selectedParent := ghostdagData.SelectedParent()
	blues := ghostdagData.MergeSetBlues()
	reds := ghostdagData.MergeSetReds()

	key := make([]byte, 0, 8+(1+len(blues)+len(reds))*externalapi.DomainHashSize)
	if selectedParent != nil {
		key = selectedParent.AppendBytes(key)
	} else {
		key = append(key, make([]byte, externalapi.DomainHashSize)...)
	}
	key = binary.LittleEndian.AppendUint32(key, uint32(len(blues)))
	for _, blue := range blues {
		key = blue.AppendBytes(key)
	}
	key = binary.LittleEndian.AppendUint32(key, uint32(len(reds)))
	for _, red := range reds {
		key = red.AppendBytes(key)
	}
	return string(key)
}

// Get returns the value remembered for key.
func (m *Memo[V]) Get(key string) (V, bool) {
	m.lock.Lock()
	defer m.lock.Unlock()
	if value, ok := m.current[key]; ok {
		return value, true
	}
	value, ok := m.previous[key]
	if ok {
		m.addLocked(key, value)
	}
	return value, ok
}

// Add remembers value for key.
func (m *Memo[V]) Add(key string, value V) {
	m.lock.Lock()
	defer m.lock.Unlock()
	m.addLocked(key, value)
}

func (m *Memo[V]) addLocked(key string, value V) {
	if _, ok := m.current[key]; ok {
		return
	}
	if len(m.current) >= m.capacity {
		m.previous = m.current
		m.current = make(map[string]V, m.capacity)
	}
	m.current[key] = value
}
