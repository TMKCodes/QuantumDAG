package consensus_test

import (
	"fmt"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig/dagtest"
)

// TestVirtualTableRestampsATransactionVirtualMergedEarly reproduces the testnet halt on block b454a38d (DAA 9219).
// Its miner's node held three coins of one transaction in virtual's UTXO table at DAA stamp 8118 while every
// multiset, its own included, had them at 8117: the header's commitment is reproduced exactly by removing those
// three coins at 8118 instead of 8117. A coin's stamp enters a commitment only when the coin is spent, so the
// drift was invisible for 1,100 blocks, until b454 spent them and the rest of the network disqualified it.
//
// A one-higher stamp is virtual's DAA score over the block that should have stamped the coin: virtual accepted the
// transaction first, at its own score, and the chain block that later accepted it has a score one lower. Here B
// carries transaction T and S is B's sibling, so virtual over {B, S} accepts T at P+3. Then C, a child of B only,
// becomes the selected tip and accepts T at its own score P+2, and virtual's table must be restamped to that.
// TestVirtualTableRestampsTheSelectedParentsCoinbase covers the same move for the selected parent's coinbase only.
func TestVirtualTableRestampsATransactionVirtualMergedEarly(t *testing.T) {
	for _, deferC := range []bool{false, true} {
		t.Run(fmt.Sprintf("deferC=%t", deferC), func(t *testing.T) {
			virtualMergedEarlyScenario(t, deferC)
		})
	}
}

func virtualMergedEarlyScenario(t *testing.T, deferC bool) {
	params := dagtest.MainnetParams()
	params.BlockCoinbaseMaturity = 0
	config := &consensus.Config{Params: params}
	config.SkipProofOfWork = true
	tc, teardown, err := consensus.NewFactory().NewTestConsensus(config, "VirtualMergedEarly")
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardown(false)

	scriptPublicKey, redeemScript := testutils.OpTrueScript()
	signatureScript, err := txscript.PayToScriptHashSignatureScript(redeemScript, nil)
	if err != nil {
		t.Fatalf("signature script: %+v", err)
	}
	coinbaseData := func(tag string) *externalapi.DomainCoinbaseData {
		return &externalapi.DomainCoinbaseData{ScriptPublicKey: scriptPublicKey, ExtraData: []byte(tag)}
	}
	insert := func(tag string, updateVirtual bool, parents []*externalapi.DomainHash,
		transactions ...*externalapi.DomainTransaction) *externalapi.DomainBlock {
		t.Helper()
		block, _, err := tc.BuildBlockWithParents(parents, coinbaseData(tag), transactions)
		if err != nil {
			t.Fatalf("%s: BuildBlockWithParents: %+v", tag, err)
		}
		if err := tc.ValidateAndInsertBlock(relayed(block), updateVirtual, true); err != nil {
			t.Fatalf("%s: ValidateAndInsertBlock: %+v", tag, err)
		}
		return block
	}
	hashOf := consensushashing.BlockHash
	checkTable := func(when string) {
		t.Helper()
		if problem := virtualTableDrift(tc); problem != "" {
			t.Fatalf("%s: %s", when, problem)
		}
	}

	parent := config.GenesisHash
	var prefix []*externalapi.DomainBlock
	for i := 0; i < 6; i++ {
		block := insert(fmt.Sprintf("prefix%d", i), true, []*externalapi.DomainHash{parent})
		prefix = append(prefix, block)
		parent = hashOf(block)
	}
	checkTable("after the prefix")

	funding := prefix[1].Transactions[0]
	transactionT := &externalapi.DomainTransaction{
		Version: constants.MaxTransactionVersion,
		Inputs: []*externalapi.DomainTransactionInput{{
			PreviousOutpoint: externalapi.DomainOutpoint{TransactionID: *consensushashing.TransactionID(funding), Index: 0},
			SignatureScript:  signatureScript,
			Sequence:         constants.MaxTxInSequenceNum,
		}},
		Outputs: []*externalapi.DomainTransactionOutput{
			{Value: funding.Outputs[0].Value / 3, ScriptPublicKey: scriptPublicKey},
			{Value: funding.Outputs[0].Value / 3, ScriptPublicKey: scriptPublicKey},
			{Value: funding.Outputs[0].Value/3 - 10_000, ScriptPublicKey: scriptPublicKey},
		},
		Payload: []byte{},
	}
	outputOfT := externalapi.NewDomainOutpoint(consensushashing.TransactionID(transactionT), 0)

	blockB := insert("B", true, []*externalapi.DomainHash{parent}, transactionT)
	blockS := insert("S", true, []*externalapi.DomainHash{parent})
	checkTable("after virtual merged B and S")

	selectedBefore, err := tc.GetVirtualSelectedParent()
	if err != nil {
		t.Fatalf("GetVirtualSelectedParent: %+v", err)
	}
	virtualDAABefore, err := tc.GetVirtualDAAScore()
	if err != nil {
		t.Fatalf("GetVirtualDAAScore: %+v", err)
	}
	stampBefore, held := tableStamp(t, tc, outputOfT)
	if !held {
		t.Fatalf("setup: T's output is not in virtual's table while virtual merges B")
	}
	t.Logf("virtual over {B, S}: selected parent is %s, virtual DAA %d, T's output stamped %d",
		map[bool]string{true: "B", false: "S"}[selectedBefore.Equal(hashOf(blockB))], virtualDAABefore, stampBefore)

	blockC := insert("C", !deferC, []*externalapi.DomainHash{hashOf(blockB)})
	if deferC {
		if err := tc.ResolveVirtual(nil); err != nil {
			t.Fatalf("ResolveVirtual: %+v", err)
		}
	}
	selectedAfter, err := tc.GetVirtualSelectedParent()
	if err != nil {
		t.Fatalf("GetVirtualSelectedParent: %+v", err)
	}
	if !selectedAfter.Equal(hashOf(blockC)) {
		t.Fatalf("setup: C did not become virtual's selected parent")
	}
	cDAA := blockC.Header.DAAScore()
	stampAfter, held := tableStamp(t, tc, outputOfT)
	if !held {
		t.Fatalf("T's output is missing from virtual's table after C accepted T")
	}
	if stampAfter != cDAA {
		t.Errorf("virtual's table holds T's output at stamp %d; C, which accepted T, has DAA score %d", stampAfter, cDAA)
	}
	checkTable("after C became the selected tip")

	// The coin's stamp only reaches a commitment when the coin is spent: a block spending all three of T's outputs
	// must be built and accepted with a commitment the node itself agrees with.
	var inputs []*externalapi.DomainTransactionInput
	var total uint64
	for i, output := range transactionT.Outputs {
		inputs = append(inputs, &externalapi.DomainTransactionInput{
			PreviousOutpoint: externalapi.DomainOutpoint{TransactionID: outputOfT.TransactionID, Index: uint32(i)},
			SignatureScript:  signatureScript,
			Sequence:         constants.MaxTxInSequenceNum,
		})
		total += output.Value
	}
	spendAll := &externalapi.DomainTransaction{
		Version: constants.MaxTransactionVersion,
		Inputs:  inputs,
		Outputs: []*externalapi.DomainTransactionOutput{{Value: total - 10_000, ScriptPublicKey: scriptPublicKey}},
		Payload: []byte{},
	}
	blockD := insert("D", true, []*externalapi.DomainHash{hashOf(blockC), hashOf(blockS)}, spendAll)
	blockE := insert("E", true, []*externalapi.DomainHash{hashOf(blockD)})
	for _, block := range []*externalapi.DomainBlock{blockD, blockE} {
		info, err := tc.GetBlockInfo(hashOf(block))
		if err != nil {
			t.Fatalf("GetBlockInfo: %+v", err)
		}
		if info.BlockStatus != externalapi.StatusUTXOValid {
			t.Errorf("block %s is %s, want UTXO-valid", hashOf(block), info.BlockStatus)
		}
	}
	checkTable("after T's outputs were spent")
}

// tableStamp returns the DAA stamp virtual's UTXO table holds for outpoint, and whether it holds it.
func tableStamp(t *testing.T, tc testapi.TestConsensus, outpoint *externalapi.DomainOutpoint) (uint64, bool) {
	t.Helper()
	entry, found, err := tc.ConsensusStateStore().UTXOByOutpoint(tc.DatabaseContext(), model.NewStagingArea(), outpoint)
	if err != nil {
		t.Fatalf("UTXOByOutpoint: %+v", err)
	}
	if !found || entry == nil {
		return 0, false
	}
	return entry.BlockDAAScore(), true
}
