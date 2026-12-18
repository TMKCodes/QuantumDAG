package consensusstatemanager_test

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// BenchmarkInsertBlocksWithTransactions measures how fast a node inserts blocks full of transactions,
// updating virtual after each one as block relay does: the block's own UTXO verification, virtual
// resolution and the database commit, all under the consensus lock. It reports ms/block and tx/s.
//
// The transactions spend OP_TRUE outputs, so no signature is verified: what is measured is everything
// else - UTXO lookups and diffs, acceptance data, the multiset, serialization and the database. A
// network's signatures are verified at mempool admission and found in the signature caches when
// the block arrives. Rounds of one to three sibling blocks on the same tips give virtual and the next
// chain block merge sets wider than one block, as at 10 blocks per second.
//
// Each iteration builds nothing: the blocks are mined once, and every iteration inserts them into a
// fresh consensus, untimed up to the first transaction block.
func BenchmarkInsertBlocksWithTransactions(b *testing.B) {
	for _, txsPerBlock := range []int{500, 1000} {
		var setup, timed []*externalapi.DomainBlock
		for _, reuse := range []bool{true, false} {
			name := fmt.Sprintf("%d-tx", txsPerBlock)
			if !reuse {
				name += "-no-virtual-state-reuse"
			}
			b.Run(name, func(b *testing.B) {
				if setup == nil {
					setup, timed = mineInsertThroughputBlocks(b, txsPerBlock, 15, 3)
				}
				txCount := 0
				for _, block := range timed {
					txCount += len(block.Transactions) - 1
				}
				var reused int64
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					b.StopTimer()
					peer, teardown := newInsertThroughputConsensus(b, fmt.Sprintf("peer%d", i))
					peer.ConsensusStateManager().SetVirtualStateReuse(reuse)
					for _, block := range setup {
						if err := peer.ValidateAndInsertBlock(block.Clone(), true, true); err != nil {
							b.Fatalf("setup block: %+v", err)
						}
					}
					reusedBefore := peer.ConsensusStateManager().VirtualStateReuses()
					b.StartTimer()
					for _, block := range timed {
						if err := peer.ValidateAndInsertBlock(block.Clone(), true, true); err != nil {
							b.Fatalf("transaction block: %+v", err)
						}
					}
					b.StopTimer()
					reused += peer.ConsensusStateManager().VirtualStateReuses() - reusedBefore
					teardown(false)
				}
				perIteration := b.Elapsed().Seconds() / float64(b.N)
				b.ReportMetric(perIteration*1000/float64(len(timed)), "ms/block")
				b.ReportMetric(float64(txCount)/perIteration, "tx/s")
				// The share of blocks resolved by taking over virtual's state (virtual_state_reuse.go).
				b.ReportMetric(float64(reused)/float64(b.N*len(timed)), "reused/block")
			})
		}
	}
}

func newInsertThroughputConsensus(b testing.TB, name string) (testapi.TestConsensus, func(keepDataDir bool)) {
	b.Helper()
	config := &consensus.Config{Params: dagconfig.TestnetParams}
	config.SkipProofOfWork = true
	config.BlockCoinbaseMaturity = 0
	tc, teardown, err := consensus.NewFactory().NewTestConsensus(config, strings.ReplaceAll(b.Name(), "/", "_")+"_"+name)
	if err != nil {
		b.Fatalf("NewTestConsensus: %+v", err)
	}
	return tc, teardown
}

// mineInsertThroughputBlocks mines the benchmark's blocks: setup blocks whose coinbases are split into
// many outputs, then rounds of one to maxWidth sibling blocks of txsPerBlock one-input, two-output
// transactions each, every transaction spending a different output.
func mineInsertThroughputBlocks(b testing.TB, txsPerBlock, rounds, maxWidth int) (setup, timed []*externalapi.DomainBlock) {
	b.Helper()
	rng := rand.New(rand.NewSource(1))
	miner, teardown := newInsertThroughputConsensus(b, "miner")
	defer teardown(false)

	scriptPublicKey, redeemScript := testutils.OpTrueScript()
	signatureScript, err := txscript.PayToScriptHashSignatureScript(redeemScript, nil)
	if err != nil {
		b.Fatalf("PayToScriptHashSignatureScript: %+v", err)
	}
	const fee = 10_000
	spend := func(outpoint externalapi.DomainOutpoint, value uint64, outputs int) *externalapi.DomainTransaction {
		transaction := &externalapi.DomainTransaction{
			Version: constants.MaxTransactionVersion,
			Inputs: []*externalapi.DomainTransactionInput{{
				PreviousOutpoint: outpoint,
				SignatureScript:  signatureScript,
				Sequence:         constants.MaxTxInSequenceNum,
			}},
			Payload: []byte{},
		}
		for range outputs {
			transaction.Outputs = append(transaction.Outputs, &externalapi.DomainTransactionOutput{
				ScriptPublicKey: scriptPublicKey, Value: (value - fee) / uint64(outputs)})
		}
		return transaction
	}
	mine := func(parents []*externalapi.DomainHash, transactions []*externalapi.DomainTransaction,
		into *[]*externalapi.DomainBlock,
	) {
		if parents == nil {
			parents, err = miner.Tips()
			if err != nil {
				b.Fatalf("Tips: %+v", err)
			}
		}
		hash, _, err := miner.AddBlock(parents, nil, transactions)
		if err != nil {
			b.Fatalf("AddBlock: %+v", err)
		}
		block, found, err := miner.GetBlock(hash)
		if err != nil || !found {
			b.Fatalf("GetBlock %s: found=%t err=%+v", hash, found, err)
		}
		*into = append(*into, block)
	}

	// One coinbase per fan of fanOut outputs. A coinbase pays the blocks it merges, so the first ones
	// may pay nothing this test can spend; mining goes on until there are enough, then two more blocks
	// so the last coinbases used are accepted.
	const fanOut = 100
	fans := (txsPerBlock*rounds*maxWidth + fanOut - 1) / fanOut
	var pendingFans []*externalapi.DomainTransaction
	for len(pendingFans) < fans {
		mine(nil, nil, &setup)
		coinbase := setup[len(setup)-1].Transactions[0]
		for index, output := range coinbase.Outputs {
			if output.ScriptPublicKey.Equal(scriptPublicKey) && output.Value > fee+fanOut*fee {
				outpoint := externalapi.DomainOutpoint{TransactionID: *consensushashing.TransactionID(coinbase), Index: uint32(index)}
				pendingFans = append(pendingFans, spend(outpoint, output.Value, fanOut))
				break
			}
		}
	}
	mine(nil, nil, &setup)
	mine(nil, nil, &setup)
	type spendable struct {
		outpoint externalapi.DomainOutpoint
		value    uint64
	}
	var outputs []spendable
	for len(pendingFans) > 0 {
		batch := pendingFans[:min(20, len(pendingFans))]
		pendingFans = pendingFans[len(batch):]
		mine(nil, batch, &setup)
		for _, fan := range batch {
			id := *consensushashing.TransactionID(fan)
			for index, output := range fan.Outputs {
				outputs = append(outputs, spendable{externalapi.DomainOutpoint{TransactionID: id, Index: uint32(index)}, output.Value})
			}
		}
	}
	mine(nil, nil, &setup)
	mine(nil, nil, &setup)
	if len(outputs) < txsPerBlock*rounds*maxWidth {
		b.Fatalf("mined %d spendable outputs, need %d", len(outputs), txsPerBlock*rounds*maxWidth)
	}

	for range rounds {
		parents, err := miner.Tips()
		if err != nil {
			b.Fatalf("Tips: %+v", err)
		}
		for range 1 + rng.Intn(maxWidth) {
			transactions := make([]*externalapi.DomainTransaction, 0, txsPerBlock)
			for _, output := range outputs[:txsPerBlock] {
				transactions = append(transactions, spend(output.outpoint, output.value, 2))
			}
			outputs = outputs[txsPerBlock:]
			mine(parents, transactions, &timed)
		}
	}
	return setup, timed
}
