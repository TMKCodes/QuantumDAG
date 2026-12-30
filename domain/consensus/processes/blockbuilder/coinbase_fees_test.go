package blockbuilder_test

import (
	"slices"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/merkle"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionhelper"
)

// TestBuiltCoinbasePaysTheFeesOfTheMergeSet pins the one property that connects block creation to
// block validation: a block this node builds has to pass this node's own coinbase check.
//
// The coinbase pays each merged block its subsidy plus the fees of the transactions that block's
// acceptance data says were accepted, and the two sides read that from different places - the
// builder from virtual's acceptance data, the validator from acceptance data it recalculates for the
// block being validated. Nothing else in the suite makes them meet over a merge set that actually
// carries a fee, so a builder that credits only subsidies builds a block every validator rejects
// with ErrBadCoinbaseTransaction, and the only place it shows up is mainnet.
func TestBuiltCoinbasePaysTheFeesOfTheMergeSet(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		consensusConfig.BlockCoinbaseMaturity = 0
		factory := consensus.NewFactory()
		tc, teardown, err := factory.NewTestConsensus(consensusConfig, "TestBuiltCoinbasePaysTheFeesOfTheMergeSet")
		if err != nil {
			t.Fatalf("Error setting up consensus: %+v", err)
		}
		defer teardown(false)

		// A transaction to fund the fee-paying one. Its outputs are put straight into virtual's UTXO
		// set, which is what StageTransactionOutputsToVirtual is for, so the funding transaction
		// itself needs no history.
		bootstrapTransaction := testutils.CreateTransactionWithOutput(10000)
		err = testutils.StageTransactionOutputsToVirtual(tc, bootstrapTransaction, 0)
		if err != nil {
			t.Fatalf("StageTransactionOutputsToVirtual: %+v", err)
		}
		fundingTransaction, err := testutils.CreateTransaction(bootstrapTransaction, 0)
		if err != nil {
			t.Fatalf("Error creating the funding transaction: %+v", err)
		}
		fundingBlockHash, _, err := tc.AddBlock([]*externalapi.DomainHash{consensusConfig.GenesisHash}, nil,
			[]*externalapi.DomainTransaction{fundingTransaction})
		if err != nil {
			t.Fatalf("Error creating the funding block: %+v", err)
		}

		const fee = uint64(880)
		feePayingTransaction, err := testutils.CreateTransaction(fundingTransaction, fee)
		if err != nil {
			t.Fatalf("Error creating the fee paying transaction: %+v", err)
		}
		mergedBlockHash, _, err := tc.AddBlock([]*externalapi.DomainHash{fundingBlockHash}, nil,
			[]*externalapi.DomainTransaction{feePayingTransaction})
		if err != nil {
			t.Fatalf("Error creating the block that carries the fee: %+v", err)
		}

		// Virtual now merges the block that carries the fee. Read the fee back out of virtual's own
		// acceptance data rather than trusting the arithmetic above, so the test cannot pass by
		// building a coinbase for a merge set that carries nothing.
		stagingArea := model.NewStagingArea()
		virtualAcceptanceData, err := tc.AcceptanceDataStore().Get(tc.DatabaseContext(), stagingArea,
			model.VirtualBlockHash)
		if err != nil {
			t.Fatalf("Error getting virtual's acceptance data: %+v", err)
		}
		acceptedFeeTotal := uint64(0)
		for _, blockAcceptanceData := range virtualAcceptanceData {
			for _, txAcceptanceData := range blockAcceptanceData.TransactionAcceptanceData {
				if txAcceptanceData.IsAccepted {
					acceptedFeeTotal += txAcceptanceData.Fee
				}
			}
		}
		if acceptedFeeTotal != fee {
			t.Fatalf("virtual's acceptance data carries %d in fees, want %d - the merge set does not hold the "+
				"fee this test is about (merged block %s)", acceptedFeeTotal, fee, mergedBlockHash)
		}

		block, err := tc.BuildBlock(&externalapi.DomainCoinbaseData{
			ScriptPublicKey: &externalapi.ScriptPublicKey{Script: nil, Version: 0},
			ExtraData:       nil,
		}, nil)
		if err != nil {
			t.Fatalf("Error building the block: %+v", err)
		}

		// The validator recalculates the acceptance data for this block and rebuilds the coinbase it
		// expects from it. If the builder credited only subsidies, this is where it is caught.
		err = tc.ValidateAndInsertBlock(block, true, true)
		if err != nil {
			t.Fatalf("The block this node built was rejected by this node: %+v", err)
		}
	})
}

// TestBuiltCoinbasePaysBluesToTheirMinersAndRedsToTheMerger pins who is paid for a merge set: each blue
// block's own miner in its own output, in hash order, and the miner of the merging block for all red
// blocks together, in one last output.
//
// Which blocks those are was once answered about virtual by the builder and about the block itself by the
// validator, and the two can disagree, which rejects a block this node built. So the built block must also
// be accepted, and the same block with the red reward paid to anybody else must not be.
func TestBuiltCoinbasePaysBluesToTheirMinersAndRedsToTheMerger(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		factory := consensus.NewFactory()
		tc, teardown, err := factory.NewTestConsensus(consensusConfig,
			"TestBuiltCoinbasePaysBluesToTheirMinersAndRedsToTheMerger")
		if err != nil {
			t.Fatalf("Error setting up consensus: %+v", err)
		}
		defer teardown(false)

		// Every block has its own miner.
		miners := make(map[externalapi.DomainHash]*externalapi.ScriptPublicKey)
		addBlock := func(parent *externalapi.DomainHash) *externalapi.DomainHash {
			miner := &externalapi.ScriptPublicKey{Script: []byte{byte(len(miners))}, Version: 0}
			hash, _, err := tc.AddBlock([]*externalapi.DomainHash{parent},
				&externalapi.DomainCoinbaseData{ScriptPublicKey: miner}, nil)
			if err != nil {
				t.Fatalf("Error adding block %d: %+v", len(miners), err)
			}
			miners[*hash] = miner
			return hash
		}

		// A long chain that ends in two siblings, and a short branch from genesis that it leaves red.
		tip := consensusConfig.GenesisHash
		for range 10 {
			tip = addBlock(tip)
		}
		addBlock(tip)
		addBlock(tip)
		branch := consensusConfig.GenesisHash
		for range 3 {
			branch = addBlock(branch)
		}

		virtualGHOSTDAGData, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), model.NewStagingArea(),
			model.VirtualBlockHash, false)
		if err != nil {
			t.Fatalf("Error getting virtual's GHOSTDAG data: %+v", err)
		}
		blues := slices.Clone(virtualGHOSTDAGData.MergeSetBlues())
		reds := virtualGHOSTDAGData.MergeSetReds()
		if len(blues) < 2 || len(reds) < 2 {
			t.Fatalf("virtual merges %d blues and %d reds, want at least 2 of each - the case this test is about "+
				"did not happen", len(blues), len(reds))
		}
		slices.SortFunc(blues, func(a, b *externalapi.DomainHash) int {
			if a.Less(b) {
				return -1
			}
			return 1
		})

		// None of these blocks carries a transaction, so each is worth its subsidy.
		subsidy := func(hash *externalapi.DomainHash) uint64 {
			subsidy, err := tc.CoinbaseManager().CalcBlockSubsidy(model.NewStagingArea(), hash)
			if err != nil {
				t.Fatalf("CalcBlockSubsidy: %+v", err)
			}
			return subsidy
		}
		merger := &externalapi.ScriptPublicKey{Script: []byte{0xff}, Version: 0}
		var want []*externalapi.DomainTransactionOutput
		for _, blue := range blues {
			want = append(want, &externalapi.DomainTransactionOutput{Value: subsidy(blue), ScriptPublicKey: miners[*blue]})
		}
		redReward := uint64(0)
		for _, red := range reds {
			redReward += subsidy(red)
		}
		want = append(want, &externalapi.DomainTransactionOutput{Value: redReward, ScriptPublicKey: merger})

		block, err := tc.BuildBlock(&externalapi.DomainCoinbaseData{ScriptPublicKey: merger}, nil)
		if err != nil {
			t.Fatalf("Error building the block: %+v", err)
		}
		got := block.Transactions[transactionhelper.CoinbaseTransactionIndex].Outputs
		if !slices.EqualFunc(got, want, (*externalapi.DomainTransactionOutput).Equal) {
			t.Fatalf("the built coinbase pays %v, want %v", got, want)
		}

		// The old rule: the red reward goes to a red block's own miner.
		stolen := block.Clone()
		outputs := stolen.Transactions[transactionhelper.CoinbaseTransactionIndex].Outputs
		outputs[len(outputs)-1].ScriptPublicKey = miners[*reds[0]]
		header := stolen.Header.ToMutable()
		header.SetHashMerkleRoot(merkle.CalculateHashMerkleRoot(stolen.Transactions))
		stolen.Header = header.ToImmutable()
		err = tc.ValidateAndInsertBlock(stolen, true, true)
		if err != nil {
			t.Fatalf("ValidateAndInsertBlock: %+v", err)
		}
		requireStatus(t, tc, stolen, externalapi.StatusDisqualifiedFromChain)

		err = tc.ValidateAndInsertBlock(block, true, true)
		if err != nil {
			t.Fatalf("The block this node built was rejected by this node: %+v", err)
		}
		requireStatus(t, tc, block, externalapi.StatusUTXOValid)
	})
}

func requireStatus(t *testing.T, tc testapi.TestConsensus, block *externalapi.DomainBlock,
	want externalapi.BlockStatus,
) {
	t.Helper()
	got, err := tc.BlockStatusStore().Get(tc.DatabaseContext(), model.NewStagingArea(), consensushashing.BlockHash(block))
	if err != nil {
		t.Fatalf("Error getting the block's status: %+v", err)
	}
	if got != want {
		t.Fatalf("the block has status %s, want %s", got, want)
	}
}
