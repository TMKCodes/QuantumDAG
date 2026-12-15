package consensus

import (
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// TestCachedReadsWaitForTheConsensusLock pins that the public reads which go through the stores'
// caches wait for the consensus lock. A cache miss reads the database and then caches what it read,
// so a read running alongside a block commit can put the pre-commit record back into the cache after
// the commit cached the new one. When that record was virtual's GHOSTDAG data, the node verified the
// next block against the previous selected tip, corrupted its UTXO diff chain, and from then on
// disqualified blocks every other node accepted. GetVirtualInfo, called by the relay flow for every
// block, ran without the lock.
//
// GetBlock, GetBlockInfo and the other lock-free getters read the database without caching, which is
// what makes them safe without the lock; TestGetBlockWhileBlocksAreAdded covers them.
func TestCachedReadsWaitForTheConsensusLock(t *testing.T) {
	config := &Config{Params: dagconfig.SimnetParams}
	config.SkipProofOfWork = true
	tc, teardown, err := NewFactory().NewTestConsensus(config, "TestCachedReadsWaitForTheConsensusLock")
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardown(false)

	tip := config.GenesisHash
	for range 3 {
		tip, _, err = tc.AddBlock([]*externalapi.DomainHash{tip}, nil, nil)
		if err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}
	}

	reads := map[string]func() error{
		"GetVirtualInfo": func() error {
			_, err := tc.GetVirtualInfo()
			return err
		},
		"GetBlockRelations": func() error {
			_, _, err := tc.GetBlockRelations(tip)
			return err
		},
		"GetBlockAcceptanceData": func() error {
			_, err := tc.GetBlockAcceptanceData(tip)
			return err
		},
		"GetBlocksAcceptanceData": func() error {
			_, err := tc.GetBlocksAcceptanceData([]*externalapi.DomainHash{tip})
			return err
		},
	}

	lock := tc.(*testConsensus).consensus.lock
	for name, read := range reads {
		lock.Lock()
		done := make(chan error, 1)
		go func() { done <- read() }()
		select {
		case err := <-done:
			lock.Unlock()
			t.Fatalf("%s returned (err %v) while another caller held the consensus lock", name, err)
		case <-time.After(200 * time.Millisecond):
		}
		lock.Unlock()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: %+v", name, err)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("%s did not return after the consensus lock was released", name)
		}
	}
}
