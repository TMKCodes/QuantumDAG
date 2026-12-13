package consensusstatemanager

import (
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
)

// The full DiffFrom cross-check costs chunk length squared: a node must not run it unless asked to.
func TestSelectedParentDiffVerificationIsOffInTheNode(t *testing.T) {
	cases := []struct {
		setting      string
		inTestBinary bool
		want         bool
	}{
		{"", false, false},
		{"1", false, true},
		{"0", false, false},
		{"", true, true},
		{"0", true, false},
		{"1", true, true},
		{"yes", false, false},
	}
	for _, c := range cases {
		if got := selectedParentDiffVerification(c.setting, c.inTestBinary); got != c.want {
			t.Errorf("selectedParentDiffVerification(%q, %t) = %t, want %t", c.setting, c.inTestBinary, got, c.want)
		}
	}
}

// selectedParentDiffChunk builds what resolveSingleBlockStatus passes diffFromSelectedParentPast for
// the k-th chain block of a resolution chunk: the selected parent's past, a diff from virtual holding
// the changes of the k-1 blocks before it, and this block's past, a recording clone of it to which
// the block's transactions were applied. Every transaction spends one coin and creates two.
func selectedParentDiffChunk(tb testing.TB, blocksBefore, transactionsPerBlock int) (
	selectedParentPast, past externalapi.UTXODiff,
) {
	outpoint := func(block, transaction, index int) externalapi.DomainOutpoint {
		var id [externalapi.DomainHashSize]byte
		binary.LittleEndian.PutUint32(id[0:], uint32(block))
		binary.LittleEndian.PutUint32(id[4:], uint32(transaction))
		return externalapi.DomainOutpoint{
			TransactionID: *externalapi.NewDomainTransactionIDFromByteArray(&id), Index: uint32(index)}
	}
	script := &externalapi.ScriptPublicKey{Script: make([]byte, 34)}
	toAdd := map[externalapi.DomainOutpoint]externalapi.UTXOEntry{}
	toRemove := map[externalapi.DomainOutpoint]externalapi.UTXOEntry{}
	for block := 1; block <= blocksBefore; block++ {
		for transaction := 0; transaction < transactionsPerBlock; transaction++ {
			// Spends a coin from virtual's UTXO set, creates two.
			toRemove[outpoint(-block, transaction, 0)] = utxo.NewUTXOEntry(1_000_000, script, false, 1)
			for index := 0; index < 2; index++ {
				toAdd[outpoint(block, transaction, index)] = utxo.NewUTXOEntry(500_000, script, false, uint64(100+block))
			}
		}
	}
	selectedParentPast, err := utxo.NewUTXODiffFromCollections(utxo.NewUTXOCollection(toAdd), utxo.NewUTXOCollection(toRemove))
	if err != nil {
		tb.Fatal(err)
	}

	block := blocksBefore + 1
	changing, err := utxo.CloneMutableRecordingChanges(selectedParentPast)
	if err != nil {
		tb.Fatal(err)
	}
	for transaction := 0; transaction < transactionsPerBlock; transaction++ {
		spent := outpoint(-block, transaction, 0)
		tx := &externalapi.DomainTransaction{
			SubnetworkID: subnetworks.SubnetworkIDNative,
			Payload:      binary.LittleEndian.AppendUint32(nil, uint32(transaction)),
			Inputs: []*externalapi.DomainTransactionInput{{
				PreviousOutpoint: spent,
				UTXOEntry:        utxo.NewUTXOEntry(1_000_000, script, false, 1),
			}},
			Outputs: []*externalapi.DomainTransactionOutput{
				{Value: 500_000, ScriptPublicKey: script},
				{Value: 499_000, ScriptPublicKey: script},
			},
		}
		if err := changing.AddTransaction(tx, uint64(100+block)); err != nil {
			tb.Fatal(err)
		}
	}
	return selectedParentPast, changing.ToImmutable()
}

// The diff computed from the block's changes must equal the full DiffFrom on a chunk-shaped input.
func TestDiffFromSelectedParentPastMatchesFullDiffInAChunk(t *testing.T) {
	selectedParentPast, past := selectedParentDiffChunk(t, 8, 50)
	want, err := selectedParentPast.DiffFrom(past)
	if err != nil {
		t.Fatal(err)
	}
	for _, verify := range []bool{false, true} {
		saved := verifySelectedParentDiff
		verifySelectedParentDiff = verify
		got, err := (&consensusStateManager{}).diffFromSelectedParentPast(&externalapi.DomainHash{}, selectedParentPast, past)
		verifySelectedParentDiff = saved
		if err != nil {
			t.Fatalf("verify=%t: %s", verify, err)
		}
		if !got.Equal(want) {
			t.Fatalf("verify=%t: diff %s, want %s", verify, got, want)
		}
	}
}

// BenchmarkDiffFromSelectedParentPast measures one chain block of 250 transactions at growing
// positions in a resolution chunk, with and without the full DiffFrom cross-check.
func BenchmarkDiffFromSelectedParentPast(b *testing.B) {
	const transactionsPerBlock = 250
	for _, blocksBefore := range []int{0, 7, 31} {
		selectedParentPast, past := selectedParentDiffChunk(b, blocksBefore, transactionsPerBlock)
		for _, verify := range []bool{false, true} {
			b.Run(fmt.Sprintf("chunk_position=%d/verify=%t", blocksBefore+1, verify), func(b *testing.B) {
				saved := verifySelectedParentDiff
				verifySelectedParentDiff = verify
				defer func() { verifySelectedParentDiff = saved }()
				csm := &consensusStateManager{}
				for b.Loop() {
					if _, err := csm.diffFromSelectedParentPast(&externalapi.DomainHash{}, selectedParentPast, past); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
