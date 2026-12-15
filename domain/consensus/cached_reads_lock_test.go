package consensus

import (
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// TestCachedReadsWaitForTheConsensusLock pins that public reads which go through mutable store
// caches wait for the consensus lock. A cache miss reads the database and then caches what it read,
// so a read racing a block commit can restore a pre-commit record after the commit cached the new one.
//
// GetBlock, GetBlockInfo and GetVirtualInfo use uncached reads or immutable snapshots, which makes
// them safe without the lock.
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

func TestGetVirtualInfoReadsSnapshotWithoutConsensusLock(t *testing.T) {
	config := &Config{Params: dagconfig.SimnetParams}
	config.SkipProofOfWork = true
	tc, teardown, err := NewFactory().NewTestConsensus(config, "TestGetVirtualInfoReadsSnapshotWithoutConsensusLock")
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

	first, err := tc.GetVirtualInfo()
	if err != nil {
		t.Fatalf("GetVirtualInfo: %+v", err)
	}
	if len(first.ParentHashes) == 0 {
		t.Fatal("GetVirtualInfo returned no virtual parents")
	}
	first.ParentHashes[0] = nil
	if cached, err := tc.GetVirtualInfo(); err != nil {
		t.Fatalf("GetVirtualInfo from snapshot: %+v", err)
	} else if len(cached.ParentHashes) == 0 || cached.ParentHashes[0] == nil {
		t.Fatal("caller mutation changed the published virtual-info snapshot")
	}

	lock := tc.(*testConsensus).consensus.lock
	lock.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := tc.GetVirtualInfo()
		done <- err
	}()
	select {
	case err := <-done:
		lock.Unlock()
		if err != nil {
			t.Fatalf("GetVirtualInfo while consensus lock was held: %+v", err)
		}
	case <-time.After(200 * time.Millisecond):
		lock.Unlock()
		t.Fatal("GetVirtualInfo waited for the consensus lock despite a published snapshot")
	}

	tip, _, err = tc.AddBlock([]*externalapi.DomainHash{tip}, nil, nil)
	if err != nil {
		t.Fatalf("AddBlock after snapshot: %+v", err)
	}
	updated, err := tc.GetVirtualInfo()
	if err != nil {
		t.Fatalf("GetVirtualInfo after block insertion: %+v", err)
	}
	if updated.BlueScore <= first.BlueScore {
		t.Fatalf("virtual blue score did not advance after block insertion: before=%d after=%d",
			first.BlueScore, updated.BlueScore)
	}
}
