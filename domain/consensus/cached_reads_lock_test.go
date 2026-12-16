package consensus

import (
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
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

// TestGetVirtualStateIsPublishedWithEveryMoveOfVirtual pins that a block insertion which moves virtual
// publishes virtual's state, so GetVirtualState - asked twice per relayed block - needs neither the
// consensus lock nor a scan of virtual's DAA window, and that it agrees with GetVirtualInfo on everything
// but Bits, which it leaves zero and GetVirtualInfo computes on demand.
func TestGetVirtualStateIsPublishedWithEveryMoveOfVirtual(t *testing.T) {
	config := &Config{Params: dagconfig.SimnetParams}
	config.SkipProofOfWork = true
	tc, teardown, err := NewFactory().NewTestConsensus(config, "TestGetVirtualStateIsPublishedWithEveryMoveOfVirtual")
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardown(false)

	tip := config.GenesisHash
	for i := range 5 {
		tip, _, err = tc.AddBlock([]*externalapi.DomainHash{tip}, nil, nil)
		if err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}

		lock := tc.(*testConsensus).consensus.lock
		lock.Lock()
		done := make(chan *externalapi.VirtualInfo, 1)
		go func() {
			state, err := tc.GetVirtualState()
			if err != nil {
				t.Errorf("GetVirtualState: %+v", err)
			}
			done <- state
		}()
		var state *externalapi.VirtualInfo
		select {
		case state = <-done:
			lock.Unlock()
		case <-time.After(200 * time.Millisecond):
			lock.Unlock()
			t.Fatalf("GetVirtualState after block %d waited for the consensus lock: the insertion did not "+
				"publish virtual's state", i)
		}
		if state == nil {
			t.FailNow()
		}

		info, err := tc.GetVirtualInfo()
		if err != nil {
			t.Fatalf("GetVirtualInfo: %+v", err)
		}
		if state.Bits != 0 {
			t.Fatalf("GetVirtualState returned bits %d, expected them left zero", state.Bits)
		}
		if !externalapi.HashesEqual(state.ParentHashes, info.ParentHashes) || state.DAAScore != info.DAAScore ||
			state.BlueScore != info.BlueScore || state.PastMedianTime != info.PastMedianTime {
			t.Fatalf("GetVirtualState %+v disagrees with GetVirtualInfo %+v", state, info)
		}
		if len(state.ParentHashes) != 1 || !state.ParentHashes[0].Equal(tip) {
			t.Fatalf("virtual's parents are %v, expected only the new tip %s", state.ParentHashes, tip)
		}

		stagingArea := model.NewStagingArea()
		bits, err := tc.DifficultyManager().RequiredDifficulty(stagingArea, model.VirtualBlockHash)
		if err != nil {
			t.Fatalf("RequiredDifficulty: %+v", err)
		}
		if info.Bits != bits {
			t.Fatalf("GetVirtualInfo returned bits %d, but virtual's required difficulty is %d", info.Bits, bits)
		}
	}
}
