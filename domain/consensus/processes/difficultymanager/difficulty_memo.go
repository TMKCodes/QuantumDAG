package difficultymanager

import (
	"encoding/binary"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// requiredDifficultyMemo remembers the required difficulty of recently computed DAA windows, keyed by
// what determines the window.
//
// The DAA window of a block without trusted data is a function of its GHOSTDAG selected parent and its
// merge set alone: calculateBlockWindowHeap starts from the selected parent's window (cached, or walked
// down the selected chain, which the selected parent fixes) and pushes the merge set into it. The
// required difficulty is a function of the window. So two blocks with the same selected parent and the
// same blue and red merge sets have the same required difficulty, whatever their hashes.
//
// Without this, a node computed essentially one window up to four times per block: when validating the
// block, for virtual when the block became its parent, for the block template a miner asked for (whose
// prospective block has virtual's parents) and for GetVirtualInfo. Each was a scan of all
// difficultyAdjustmentWindowSize window blocks (5280 at 10 blocks per second) under the consensus lock,
// and a third of a relaying node's CPU; a single-threaded miner polling templates doubled it.
//
// The key holds the hashes themselves, not a digest of them, so two different merge sets can never share
// an entry. The memo is bounded in two generations, like timeBitsCache.
type requiredDifficultyMemo struct {
	lock     sync.Mutex
	current  map[string]uint32
	previous map[string]uint32
	capacity int
}

func newRequiredDifficultyMemo(capacity int) *requiredDifficultyMemo {
	return &requiredDifficultyMemo{
		current:  make(map[string]uint32, capacity),
		capacity: capacity,
	}
}

// requiredDifficultyMemoKey is the selected parent, then the blue and the red merge sets, each preceded
// by its length so the split between them is part of the key.
func requiredDifficultyMemoKey(ghostdagData *externalapi.BlockGHOSTDAGData) string {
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

func (m *requiredDifficultyMemo) get(key string) (uint32, bool) {
	m.lock.Lock()
	defer m.lock.Unlock()
	if bits, ok := m.current[key]; ok {
		return bits, true
	}
	bits, ok := m.previous[key]
	if ok {
		m.addLocked(key, bits)
	}
	return bits, ok
}

func (m *requiredDifficultyMemo) add(key string, bits uint32) {
	m.lock.Lock()
	defer m.lock.Unlock()
	m.addLocked(key, bits)
}

func (m *requiredDifficultyMemo) addLocked(key string, bits uint32) {
	if _, ok := m.current[key]; ok {
		return
	}
	if len(m.current) >= m.capacity {
		m.previous = m.current
		m.current = make(map[string]uint32, m.capacity)
	}
	m.current[key] = bits
}
