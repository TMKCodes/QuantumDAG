package consensusstatemanager_test

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
)

// mineParallelBranch returns the blocks a miner that saw only setup mines on top of it: rounds of one or two sibling
// blocks, carrying the transactions of the matching block in transactionsOf.
func mineParallelBranch(b testing.TB, name string, seed int64, setup, transactionsOf []*externalapi.DomainBlock,
	count int,
) []*externalapi.DomainBlock {
	b.Helper()
	miner, teardown := newInsertThroughputConsensus(b, name)
	defer teardown(false)
	for _, block := range setup {
		if err := miner.ValidateAndInsertBlock(block.Clone(), true, true); err != nil {
			b.Fatalf("setup block: %+v", err)
		}
	}
	rng := rand.New(rand.NewSource(seed))
	branch := make([]*externalapi.DomainBlock, 0, count)
	for len(branch) < count {
		parents, err := miner.Tips()
		if err != nil {
			b.Fatalf("Tips: %+v", err)
		}
		for range 1 + rng.Intn(2) {
			if len(branch) == count {
				break
			}
			var transactions []*externalapi.DomainTransaction
			if len(branch) < len(transactionsOf) {
				for _, transaction := range transactionsOf[len(branch)].Transactions[1:] {
					transactions = append(transactions, transaction.Clone())
				}
			}
			// A coinbase payload of its own keeps the two branches' blocks distinct.
			hash, _, err := miner.AddBlock(parents, &externalapi.DomainCoinbaseData{
				ScriptPublicKey: setup[0].Transactions[0].Outputs[0].ScriptPublicKey,
				ExtraData:       []byte(fmt.Sprintf("%s-%d", name, len(branch))),
			}, transactions)
			if err != nil {
				b.Fatalf("AddBlock: %+v", err)
			}
			block, found, err := miner.GetBlock(hash)
			if err != nil || !found {
				b.Fatalf("GetBlock %s: found=%t err=%+v", hash, found, err)
			}
			branch = append(branch, block)
		}
	}
	return branch
}

// BenchmarkInsertParallelBranchIBDPath measures nearly-synced IBD of a branch that forked from the node's own: the
// node mined one branch while its peer mined the other, so until the synced branch wins, every body is a tip beside
// virtual's selected parent rather than on top of it.
func BenchmarkInsertParallelBranchIBDPath(b *testing.B) {
	const branchLength = 300
	setup, carriers := mineInsertThroughputBlocks(b, 5, 160, 3)
	local := mineParallelBranch(b, "local", 1, setup, carriers, branchLength)
	synced := mineParallelBranch(b, "synced", 2, setup, carriers, branchLength)
	// update-on-top is what nearly-synced IBD does: virtual is updated only for a body on top of its selected parent.
	for _, mode := range []string{"update-each", "update-on-top"} {
		b.Run(mode, func(b *testing.B) {
			var headers, bodies float64
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				peer, teardown := newInsertThroughputConsensus(b, fmt.Sprintf("peer%d", i))
				for _, blocks := range [][]*externalapi.DomainBlock{setup, local} {
					for _, block := range blocks {
						if err := peer.ValidateAndInsertBlock(block.Clone(), true, true); err != nil {
							b.Fatalf("local block: %+v", err)
						}
					}
				}
				b.StartTimer()
				start := b.Elapsed()
				for _, block := range synced {
					if err := peer.ValidateAndInsertBlock(&externalapi.DomainBlock{Header: block.Header}, false, true); err != nil {
						b.Fatalf("header: %+v", err)
					}
				}
				headers += (b.Elapsed() - start).Seconds()
				start = b.Elapsed()
				for _, block := range synced {
					updateVirtual := true
					if mode == "update-on-top" {
						var err error
						updateVirtual, err = peer.IsVirtualSelectedParentInPastOf(consensushashing.BlockHash(block))
						if err != nil {
							b.Fatalf("IsVirtualSelectedParentInPastOf: %+v", err)
						}
					}
					if err := peer.ValidateAndInsertBlock(block.Clone(), updateVirtual, true); err != nil {
						b.Fatalf("block: %+v", err)
					}
				}
				if mode == "update-on-top" {
					if err := peer.ResolveVirtual(nil); err != nil {
						b.Fatalf("ResolveVirtual: %+v", err)
					}
				}
				bodies += (b.Elapsed() - start).Seconds()
				b.StopTimer()
				teardown(false)
			}
			b.ReportMetric(headers*1000/float64(b.N*len(synced)), "header-ms/block")
			b.ReportMetric(bodies*1000/float64(b.N*len(synced)), "body-ms/block")
		})
	}
}
