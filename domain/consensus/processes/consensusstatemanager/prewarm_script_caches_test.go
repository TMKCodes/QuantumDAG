package consensusstatemanager

import (
	"runtime"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
)

type blockingPrewarmStore struct {
	model.ConsensusStateStore
	coins   map[externalapi.DomainOutpoint]externalapi.UTXOEntry
	entered chan struct{}
	release <-chan struct{}
}

func (s blockingPrewarmStore) LookupUTXOByOutpoint(_ model.DBReader, _ *model.StagingArea,
	outpoint *externalapi.DomainOutpoint,
) (externalapi.UTXOEntry, bool, error) {
	s.entered <- struct{}{}
	<-s.release
	entry, ok := s.coins[*outpoint]
	return entry, ok, nil
}

type recordingPrewarmValidator struct {
	model.TransactionValidator
	calls     int
	daaScore  uint64
	prewarmed []*externalapi.DomainTransaction
}

func (v *recordingPrewarmValidator) PrewarmScriptCaches(transactions []*externalapi.DomainTransaction, povDAAScore uint64) {
	v.calls++
	v.daaScore = povDAAScore
	v.prewarmed = append(v.prewarmed, transactions...)
}

func prewarmTestSpend(spends *externalapi.DomainOutpoint, value uint64) *externalapi.DomainTransaction {
	script := &externalapi.ScriptPublicKey{Script: []byte{0x51}, Version: 0}
	return &externalapi.DomainTransaction{
		Inputs:  []*externalapi.DomainTransactionInput{{PreviousOutpoint: *spends}},
		Outputs: []*externalapi.DomainTransactionOutput{{Value: value, ScriptPublicKey: script}},
	}
}

// TestPrewarmMergeSetScriptCachesLeavesTheMergeSetUntouched pins what the prepass may and may not
// do. It hands the validator clones of the transactions whose inputs the selected parent's past
// view holds - once each, however many merge-set blocks carry them - skips the coinbase and every
// transaction the view cannot fully resolve, and never writes a UTXO entry into the merge set's own
// transactions, which the sequential pass would then take as already resolved.
func TestPrewarmMergeSetScriptCachesLeavesTheMergeSetUntouched(t *testing.T) {
	coinA, coinD, coinMissing := outpoint(1, 0), outpoint(4, 0), outpoint(9, 0)
	script := &externalapi.ScriptPublicKey{Script: []byte{0x51}, Version: 0}

	spendA := prewarmTestSpend(coinA, 90)
	spendA.Payload = []byte{1, 2, 3}
	spendAAgain := spendA.Clone()
	spendOutputOfA := prewarmTestSpend(externalapi.NewDomainOutpoint(consensushashing.TransactionID(spendA), 0), 80)
	spendMissing := prewarmTestSpend(coinMissing, 70)
	spendD := prewarmTestSpend(coinD, 60)
	coinbase := &externalapi.DomainTransaction{
		SubnetworkID: subnetworks.SubnetworkIDCoinbase,
		Outputs:      []*externalapi.DomainTransactionOutput{{Value: 1, ScriptPublicKey: script}},
	}
	mergeSet := []*externalapi.DomainBlock{
		{Transactions: []*externalapi.DomainTransaction{coinbase, spendA, spendOutputOfA, spendMissing}},
		{Transactions: []*externalapi.DomainTransaction{coinbase.Clone(), spendAAgain, spendD}},
	}

	validator := &recordingPrewarmValidator{}
	csm := &consensusStateManager{
		consensusStateStore: virtualCoins{coins: map[externalapi.DomainOutpoint]externalapi.UTXOEntry{
			*coinA: utxo.NewUTXOEntry(100, script, false, 1),
			*coinD: utxo.NewUTXOEntry(100, script, false, 1),
		}},
		transactionValidator: validator,
	}

	err := csm.prewarmMergeSetScriptCaches(model.NewStagingArea(), mergeSet, utxo.NewMutableUTXODiff().ToImmutable(), 1234)
	if err != nil {
		t.Fatalf("prewarmMergeSetScriptCaches: %+v", err)
	}

	if validator.calls != 1 || validator.daaScore != 1234 {
		t.Fatalf("PrewarmScriptCaches called %d times with DAA score %d, want once with 1234",
			validator.calls, validator.daaScore)
	}
	wantIDs := map[externalapi.DomainTransactionID]bool{
		*consensushashing.TransactionID(spendA): true,
		*consensushashing.TransactionID(spendD): true,
	}
	if len(validator.prewarmed) != len(wantIDs) {
		t.Fatalf("prewarmed %d transactions, want %d (the spends of A and D)", len(validator.prewarmed), len(wantIDs))
	}
	originals := map[*externalapi.DomainTransaction]bool{spendA: true, spendAAgain: true, spendD: true}
	originalByID := map[externalapi.DomainTransactionID]*externalapi.DomainTransaction{
		*consensushashing.TransactionID(spendA): spendA,
		*consensushashing.TransactionID(spendD): spendD,
	}
	for _, prewarmed := range validator.prewarmed {
		transactionID := *consensushashing.TransactionID(prewarmed)
		if !wantIDs[transactionID] {
			t.Fatalf("prewarmed unexpected transaction %s", consensushashing.TransactionID(prewarmed))
		}
		if originals[prewarmed] {
			t.Fatalf("prewarmed a merge-set transaction itself instead of a clone")
		}
		original := originalByID[transactionID]
		if len(prewarmed.Inputs) > 0 && prewarmed.Inputs[0] == original.Inputs[0] {
			t.Fatalf("prewarmed transaction shares mutable inputs with the original")
		}
		if len(prewarmed.Outputs) > 0 && prewarmed.Outputs[0] != original.Outputs[0] {
			t.Fatalf("prewarmed transaction copied the read-only outputs")
		}
		if len(original.Payload) > 0 && &prewarmed.Payload[0] != &original.Payload[0] {
			t.Fatalf("prewarmed transaction copied the read-only payload")
		}
		for i, input := range prewarmed.Inputs {
			if input.UTXOEntry == nil {
				t.Fatalf("prewarmed transaction %s input %d has no UTXO entry", consensushashing.TransactionID(prewarmed), i)
			}
		}

	}

	for _, block := range mergeSet {
		for _, transaction := range block.Transactions {
			for i, input := range transaction.Inputs {
				if input.UTXOEntry != nil {
					t.Fatalf("merge-set transaction %s input %d was given a UTXO entry by the prepass",
						consensushashing.TransactionID(transaction), i)
				}
			}
		}
	}
}

// TestPrewarmMergeSetScriptCachesSkipsASingleTransaction pins that one candidate is left to the
// sequential pass: there is nothing to run in parallel with it.
func TestPrewarmMergeSetScriptCachesSkipsASingleTransaction(t *testing.T) {
	coin := outpoint(1, 0)
	script := &externalapi.ScriptPublicKey{Script: []byte{0x51}, Version: 0}
	validator := &recordingPrewarmValidator{}
	csm := &consensusStateManager{
		consensusStateStore: virtualCoins{coins: map[externalapi.DomainOutpoint]externalapi.UTXOEntry{
			*coin: utxo.NewUTXOEntry(100, script, false, 1),
		}},
		transactionValidator: validator,
	}
	mergeSet := []*externalapi.DomainBlock{{Transactions: []*externalapi.DomainTransaction{prewarmTestSpend(coin, 90)}}}

	err := csm.prewarmMergeSetScriptCaches(model.NewStagingArea(), mergeSet, utxo.NewMutableUTXODiff().ToImmutable(), 1)
	if err != nil {
		t.Fatalf("prewarmMergeSetScriptCaches: %+v", err)
	}
	if validator.calls != 0 {
		t.Fatalf("PrewarmScriptCaches called %d times for a single candidate, want 0", validator.calls)
	}
}

func TestPrewarmMergeSetPopulatesUTXOsConcurrently(t *testing.T) {
	oldProcs := runtime.GOMAXPROCS(2)
	defer runtime.GOMAXPROCS(oldProcs)

	coinA, coinB := outpoint(1, 0), outpoint(2, 0)
	script := &externalapi.ScriptPublicKey{Script: []byte{0x51}, Version: 0}
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	store := blockingPrewarmStore{
		coins: map[externalapi.DomainOutpoint]externalapi.UTXOEntry{
			*coinA: utxo.NewUTXOEntry(100, script, false, 1),
			*coinB: utxo.NewUTXOEntry(100, script, false, 1),
		},
		entered: entered,
		release: release,
	}
	validator := &recordingPrewarmValidator{}
	csm := &consensusStateManager{
		consensusStateStore:  store,
		transactionValidator: validator,
	}
	mergeSet := []*externalapi.DomainBlock{{
		Transactions: []*externalapi.DomainTransaction{
			prewarmTestSpend(coinA, 90),
			prewarmTestSpend(coinB, 80),
		},
	}}

	done := make(chan error, 1)
	go func() {
		done <- csm.prewarmMergeSetScriptCaches(model.NewStagingArea(), mergeSet,
			utxo.NewMutableUTXODiff().ToImmutable(), 1234)
	}()

	for range 2 {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			close(release)
			<-done
			t.Fatal("UTXO population did not run concurrently")
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("prewarmMergeSetScriptCaches: %+v", err)
	}
	if len(validator.prewarmed) != 2 {
		t.Fatalf("prewarmed %d transactions, want 2", len(validator.prewarmed))
	}
}

func BenchmarkCloneTransactionForScriptPrewarm(b *testing.B) {
	transaction := &externalapi.DomainTransaction{
		Inputs:  make([]*externalapi.DomainTransactionInput, 32),
		Outputs: make([]*externalapi.DomainTransactionOutput, 32),
		Payload: make([]byte, 1024),
	}
	for i := range transaction.Inputs {
		transaction.Inputs[i] = &externalapi.DomainTransactionInput{SignatureScript: make([]byte, 128)}
		transaction.Outputs[i] = &externalapi.DomainTransactionOutput{
			ScriptPublicKey: &externalapi.ScriptPublicKey{Script: make([]byte, 128)},
		}
	}

	b.Run("deep", func(b *testing.B) {
		b.ReportAllocs()
		var clone *externalapi.DomainTransaction
		for i := 0; i < b.N; i++ {
			clone = transaction.Clone()
		}
		if clone == nil {
			b.Fatal("transaction clone is nil")
		}
	})
	b.Run("prewarm", func(b *testing.B) {
		b.ReportAllocs()
		var clone *externalapi.DomainTransaction
		for i := 0; i < b.N; i++ {
			clone = cloneTransactionForScriptPrewarm(transaction)
		}
		if clone == nil {
			b.Fatal("prewarm transaction clone is nil")
		}
	})
}
