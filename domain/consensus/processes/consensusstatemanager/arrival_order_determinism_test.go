package consensusstatemanager_test

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/multiset"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/internal/ci"
)

// TestBlockVerdictIsIndependentOfArrivalOrder is the multi-node regression test for a block that the
// node which mined it and one peer marked UTXO-valid while a third peer, running the same binary,
// disqualified it on its UTXO commitment.
//
// A block's verdict is a function of the block and its past. Nothing else may enter it: not which
// blocks a node happened to receive first, not where its virtual stood while it resolved the block.
// One consensus (the miner) builds a DAG in which the same transactions are carried by parallel
// blocks, so the same coin is merged at different DAA scores on different branches and later spent.
// That is the shape whose UTXO entries carry a branch-dependent stamp. Fresh consensuses (the peers)
// then receive those blocks in different topological orders and in each replayMode: resolving virtual
// on arrival, restarting, and the way the relay flow inserts them, with other goroutines reading
// virtual alongside. Every block's resolved and stored status must match the miner's on every peer,
// as must the final virtual UTXO set.
//
// The relay mode is what reproduces the field failure's cause: GetVirtualInfo, which the relay flow
// calls for every block, ran without the consensus lock and could cache virtual's GHOSTDAG data as
// it was before a commit. Seeding that record into a peer's cache made it disqualify 86 to 138 of
// 150 blocks the miner accepted. The readers here are what would put it there; whether they hit the
// window is timing, so TestCachedReadsWaitForTheConsensusLock pins the lock itself.
//
// Everything else is seeded, so a failure names the DAG seed, arrival order and mode that reproduce it.
func TestBlockVerdictIsIndependentOfArrivalOrder(t *testing.T) {
	const (
		ordersPerDAG    = 3
		blocksPerDAG    = 150
		maxRoundWidth   = 8
		maxTxsPerBlock  = 25
		maxParents      = 10
		forkProbability = 0.2
	)
	dagSeeds := int64(12)
	if ci.SkipLongTests {
		dagSeeds = 3 // each DAG takes 5 to 20 seconds
	}

	for dagSeed := int64(1); dagSeed <= dagSeeds; dagSeed++ {
		t.Run(fmt.Sprintf("dag-seed-%d", dagSeed), func(t *testing.T) {
			miner, teardownMiner := newArrivalOrderConsensus(t, fmt.Sprintf("miner_%d", dagSeed))
			defer teardownMiner(false)

			blocks := buildArrivalOrderDAG(t, miner, rand.New(rand.NewSource(dagSeed)),
				blocksPerDAG, maxRoundWidth, maxTxsPerBlock, maxParents, forkProbability)

			minerVerdicts := resolvedVerdicts(t, miner, blocks)
			minerUTXOSet := virtualUTXOSetHash(t, miner)

			orders := [][]*externalapi.DomainBlock{blocks}
			for orderSeed := int64(1); orderSeed < ordersPerDAG; orderSeed++ {
				orders = append(orders, randomTopologicalOrder(blocks,
					rand.New(rand.NewSource(dagSeed*1000+orderSeed))))
			}

			for orderIndex, order := range orders {
				for _, mode := range []replayMode{
					{},
					{restartEvery: 3 + orderIndex},
					{relay: true},
				} {
					label := fmt.Sprintf("dag seed %d, order %d, %s", dagSeed, orderIndex, mode)
					peer, teardownPeer := ingestInOrder(t, fmt.Sprintf("peer_%d_%d_%s", dagSeed, orderIndex,
						mode.name()), order, mode, rand.New(rand.NewSource(dagSeed*1000+int64(orderIndex))))

					if difference := firstGHOSTDAGDifference(t, miner, peer, blocks); difference != "" {
						teardownPeer(false)
						t.Fatalf("%s: %s", label, difference)
					}
					peerVerdicts := resolvedVerdicts(t, peer, blocks)
					storedStatuses := storedStatuses(t, peer, blocks)
					for _, block := range blocks {
						hash := *consensushashing.BlockHash(block)
						if minerVerdicts[hash] != peerVerdicts[hash] {
							teardownPeer(false)
							t.Fatalf("%s: block %s is %s on the miner but %s on a peer that received the "+
								"same blocks", label, &hash, minerVerdicts[hash], peerVerdicts[hash])
						}
						if stored, ok := storedStatuses[hash]; ok && stored != minerVerdicts[hash] {
							teardownPeer(false)
							t.Fatalf("%s: block %s is %s on the miner but the peer stored %s for it", label,
								&hash, minerVerdicts[hash], stored)
						}
					}
					// A relaying peer can end with a virtual that leaves out a side tip it inserted without
					// updating virtual (ResolveVirtual returns early when the selected tip did not change),
					// so its virtual UTXO set is only compared when it has the miner's virtual parents.
					if !mode.relay || sameVirtualParents(t, miner, peer) {
						if peerUTXOSet := virtualUTXOSetHash(t, peer); !peerUTXOSet.Equal(minerUTXOSet) {
							teardownPeer(false)
							t.Fatalf("%s: the peer's virtual UTXO set hashes to %s, the miner's to %s", label,
								peerUTXOSet, minerUTXOSet)
						}
					}
					teardownPeer(false)
				}
			}

			histogram := make(map[externalapi.BlockStatus]int)
			for _, verdict := range minerVerdicts {
				histogram[verdict]++
			}
			t.Logf("dag seed %d: %d blocks, verdicts %v, %d orders agree; %s", dagSeed, len(blocks), histogram,
				len(orders), describeDAGShape(t, miner, blocks))
		})
	}
}

// replayMode is how a peer receives the blocks of an arrival order.
//
// The default resolves virtual on every arrival. restartEvery > 0 closes and reopens the consensus on
// the same database after every restartEvery blocks, so the peer reads its own past back from the
// database instead of from the objects it created - what a node that restarted or evicted its caches
// does. relay follows the block relay flow: while more blocks are queued it inserts them without
// updating virtual, then either inserts one that does (which first drains virtual in chunks) or calls
// ResolveVirtual; and other goroutines read virtual, relations and acceptance data throughout, as the
// relay flows of other peers and the RPC server do.
type replayMode struct {
	restartEvery int
	relay        bool
}

func (m replayMode) String() string {
	switch {
	case m.relay:
		return "relay flow with concurrent readers"
	case m.restartEvery > 0:
		return fmt.Sprintf("restart every %d", m.restartEvery)
	}
	return "resolve on arrival"
}

func (m replayMode) name() string {
	switch {
	case m.relay:
		return "relay"
	case m.restartEvery > 0:
		return fmt.Sprintf("restart%d", m.restartEvery)
	}
	return "arrival"
}

// ingestInOrder feeds blocks to a fresh consensus in the given order, as mode says.
func ingestInOrder(t *testing.T, name string, order []*externalapi.DomainBlock, mode replayMode, rng *rand.Rand,
) (testapi.TestConsensus, func(keepDataDir bool)) {
	t.Helper()
	dataDir, err := os.MkdirTemp(filepath.Join(".", ".tmp"), "TestBlockVerdictIsIndependentOfArrivalOrder_"+name)
	if err != nil {
		t.Fatalf("MkdirTemp: %+v", err)
	}
	open := func() (testapi.TestConsensus, func(keepDataDir bool)) {
		return newArrivalOrderConsensusInDir(t, name, dataDir)
	}
	peer, teardown := open()

	var stopReaders func()
	if mode.relay {
		stopReaders = readConcurrently(t, peer, order)
	}
	deferred := 0
	for i, block := range order {
		if mode.restartEvery > 0 && i > 0 && i%mode.restartEvery == 0 {
			teardown(true)
			peer, teardown = open()
		}
		updateVirtual := true
		if mode.relay {
			// Like handleRelayInvsFlow.processBlock: defer while blocks are queued, up to a burst.
			updateVirtual = deferred >= 1+rng.Intn(12) || rng.Intn(3) == 0
		}
		if err := peer.ValidateAndInsertBlock(block.Clone(), updateVirtual, true); err != nil {
			if stopReaders != nil {
				stopReaders()
			}
			teardown(false)
			t.Fatalf("%s: inserting block %d (%s): %+v", name, i, consensushashing.BlockHash(block), err)
		}
		if updateVirtual {
			deferred = 0
			continue
		}
		deferred++
		if rng.Intn(6) == 0 {
			// Like resolveDeferredVirtual, when the queue empties.
			if err := peer.ResolveVirtual(nil); err != nil {
				t.Fatalf("%s: ResolveVirtual after block %d: %+v", name, i, err)
			}
			deferred = 0
		}
	}
	if mode.relay {
		if err := peer.ResolveVirtual(nil); err != nil {
			t.Fatalf("%s: final ResolveVirtual: %+v", name, err)
		}
		stopReaders()
	}
	return peer, teardown
}

// readConcurrently reads virtual, block relations and acceptance data from tc on other goroutines
// until the returned function is called. These reads go through the stores' caches; run without the
// consensus lock, one of them could cache virtual's GHOSTDAG data as it was before a commit, and the
// peer then disqualified blocks the miner accepted.
func readConcurrently(t *testing.T, tc testapi.TestConsensus, blocks []*externalapi.DomainBlock) func() {
	t.Helper()
	done := make(chan struct{})
	errs := make(chan error, 3)
	var wg sync.WaitGroup
	for reader := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-done:
					return
				default:
				}
				var err error
				switch reader {
				case 0:
					_, err = tc.GetVirtualInfo()
				case 1:
					// Relations and acceptance data of blocks not inserted yet are absent; only a
					// failure other than that is an error.
					_, _, err = tc.GetBlockRelations(consensushashing.BlockHash(blocks[i%len(blocks)]))
				case 2:
					_, err = tc.GetBlocksAcceptanceData([]*externalapi.DomainHash{
						consensushashing.BlockHash(blocks[i%len(blocks)])})
				}
				if err != nil && !database.IsNotFoundError(err) {
					errs <- err
					return
				}
			}
		}()
	}
	return func() {
		close(done)
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Errorf("concurrent read: %+v", err)
		}
	}
}

// storedStatuses returns the status every block has in tc's store, leaving out blocks it never
// resolved: those stay StatusUTXOPendingVerification, which differs legitimately between arrival
// orders.
func storedStatuses(t *testing.T, tc testapi.TestConsensus, blocks []*externalapi.DomainBlock,
) map[externalapi.DomainHash]externalapi.BlockStatus {
	t.Helper()
	statuses := make(map[externalapi.DomainHash]externalapi.BlockStatus, len(blocks))
	for _, block := range blocks {
		hash := consensushashing.BlockHash(block)
		status, err := tc.BlockStatusStore().Get(tc.DatabaseContext(), model.NewStagingArea(), hash)
		if err != nil {
			t.Fatalf("BlockStatusStore.Get %s: %+v", hash, err)
		}
		if status != externalapi.StatusUTXOPendingVerification {
			statuses[*hash] = status
		}
	}
	return statuses
}

func sameVirtualParents(t *testing.T, a, b testapi.TestConsensus) bool {
	t.Helper()
	parents := func(tc testapi.TestConsensus) map[externalapi.DomainHash]bool {
		info, err := tc.GetVirtualInfo()
		if err != nil {
			t.Fatalf("GetVirtualInfo: %+v", err)
		}
		set := make(map[externalapi.DomainHash]bool, len(info.ParentHashes))
		for _, parent := range info.ParentHashes {
			set[*parent] = true
		}
		return set
	}
	pa, pb := parents(a), parents(b)
	if len(pa) != len(pb) {
		return false
	}
	for parent := range pa {
		if !pb[parent] {
			return false
		}
	}
	return true
}

func newArrivalOrderConsensus(t *testing.T, name string) (testapi.TestConsensus, func(keepDataDir bool)) {
	t.Helper()
	return newArrivalOrderConsensusInDir(t, name, "")
}

func newArrivalOrderConsensusInDir(t *testing.T, name, dataDir string) (testapi.TestConsensus, func(keepDataDir bool)) {
	t.Helper()
	config := &consensus.Config{Params: dagconfig.TestnetParams}
	config.SkipProofOfWork = true
	// Coinbase outputs are what the generated transactions spend first; maturity would only make
	// the generator wait, and the stamp it compares against is exercised by the UTXO commitment.
	config.BlockCoinbaseMaturity = 0
	factory := consensus.NewFactory()
	if dataDir != "" {
		factory.SetTestDataDir(dataDir)
	}
	tc, teardown, err := factory.NewTestConsensus(config, "TestBlockVerdictIsIndependentOfArrivalOrder_"+name)
	if err != nil {
		t.Fatalf("Error setting up consensus %s: %+v", name, err)
	}
	return tc, teardown
}

// buildArrivalOrderDAG grows a DAG on miner and returns its blocks in the order they were built.
//
// Blocks come in rounds of up to maxRoundWidth siblings on the same tips, each taking one to
// maxParents of them and sometimes an older block, so merge sets are wide, branches compete and
// virtual moves between them. Transactions are drawn from a pool holding one spend of every coinbase
// and transaction seen so far, oldest first, whenever the input is in the block's past. Parallel blocks therefore carry the same transaction,
// each branch merges it at its own DAA score, and the spends of its output are validated against
// whichever stamp that branch gave it.
func buildArrivalOrderDAG(t *testing.T, miner testapi.TestConsensus, rng *rand.Rand,
	blockCount, maxRoundWidth, maxTxsPerBlock, maxParents int, forkProbability float64,
) []*externalapi.DomainBlock {
	t.Helper()

	var blocks []*externalapi.DomainBlock
	var hashes []*externalapi.DomainHash
	var pool []*externalapi.DomainTransaction
	spawned := make(map[externalapi.DomainTransactionID]struct{})
	opTrueScriptPublicKey, redeemScript := testutils.OpTrueScript()
	signatureScript, err := txscript.PayToScriptHashSignatureScript(redeemScript, nil)
	if err != nil {
		t.Fatalf("PayToScriptHashSignatureScript: %+v", err)
	}
	// spawnSpend adds to the pool one transaction spending the first output of transaction the test
	// can sign for. A coinbase pays each block it merges, so its first output can belong to genesis.
	spawnSpend := func(transaction *externalapi.DomainTransaction) {
		id := *consensushashing.TransactionID(transaction)
		if _, ok := spawned[id]; ok {
			return
		}
		for index, output := range transaction.Outputs {
			if output.Value <= 1000 || !output.ScriptPublicKey.Equal(opTrueScriptPublicKey) {
				continue
			}
			spawned[id] = struct{}{}
			pool = append(pool, &externalapi.DomainTransaction{
				Version: constants.MaxTransactionVersion,
				Inputs: []*externalapi.DomainTransactionInput{{
					PreviousOutpoint: externalapi.DomainOutpoint{TransactionID: id, Index: uint32(index)},
					SignatureScript:  signatureScript,
					Sequence:         constants.MaxTxInSequenceNum,
				}},
				Outputs: []*externalapi.DomainTransactionOutput{{
					ScriptPublicKey: opTrueScriptPublicKey,
					Value:           output.Value - 1000,
				}},
				Payload: []byte{},
			})
			return
		}
	}

	for len(blocks) < blockCount {
		// One round is what a 10 BPS network produces while a block propagates: several miners
		// building siblings on the same tips, from largely the same mempool.
		tips, err := miner.Tips()
		if err != nil {
			t.Fatalf("Tips: %+v", err)
		}
		width := 1 + rng.Intn(maxRoundWidth)
		for sibling := 0; sibling < width && len(blocks) < blockCount; sibling++ {
			parents := chooseParents(t, miner, rng, tips, hashes, maxParents, forkProbability)

			// A probe block with no transactions gives the candidate's past UTXO set: the block's own
			// transactions do not change its own past.
			_, pastDiff, err := miner.BuildBlockWithParents(parents, nil, nil)
			if err != nil {
				// The selected parent is disqualified; the miner does not build on it.
				continue
			}

			// Oldest first and mostly greedy, as a miner fills a template from its mempool, so siblings
			// carry many of the same transactions.
			var transactions []*externalapi.DomainTransaction
			chosenIDs := make(map[externalapi.DomainTransactionID]struct{})
			for _, candidate := range pool {
				if len(transactions) == maxTxsPerBlock {
					break
				}
				if rng.Float64() < 0.25 {
					continue
				}
				input := candidate.Inputs[0].PreviousOutpoint
				if _, chained := chosenIDs[input.TransactionID]; chained {
					continue
				}
				if !outpointInPast(t, miner, pastDiff, &input) {
					continue
				}
				transactions = append(transactions, candidate.Clone())
				chosenIDs[*consensushashing.TransactionID(candidate)] = struct{}{}
			}
			hash, _, err := miner.AddBlock(parents, nil, transactions)
			if err != nil {
				t.Fatalf("miner AddBlock on %v: %+v", parents, err)
			}
			block, found, err := miner.GetBlock(hash)
			if err != nil || !found {
				t.Fatalf("miner GetBlock %s: found=%t err=%+v", hash, found, err)
			}
			blocks = append(blocks, block)
			hashes = append(hashes, hash)

			for _, transaction := range block.Transactions {
				spawnSpend(transaction)
			}
		}
	}
	return blocks
}

// chooseParents picks an antichain of one to maxParents blocks: mostly the round's tips, sometimes
// an older block, which starts or extends a competing branch.
func chooseParents(t *testing.T, miner testapi.TestConsensus, rng *rand.Rand, tips, hashes []*externalapi.DomainHash,
	maxParents int, forkProbability float64,
) []*externalapi.DomainHash {
	t.Helper()
	candidates := append([]*externalapi.DomainHash(nil), tips...)
	if len(hashes) > 2 && rng.Float64() < forkProbability {
		recent := hashes[max(0, len(hashes)-30):]
		candidates = append(candidates, recent[rng.Intn(len(recent))])
	}
	rng.Shuffle(len(candidates), func(i, j int) { candidates[i], candidates[j] = candidates[j], candidates[i] })

	want := 1 + rng.Intn(maxParents)
	var parents []*externalapi.DomainHash
	stagingArea := model.NewStagingArea()
	for _, candidate := range candidates {
		if len(parents) == want {
			break
		}
		related := false
		for _, parent := range parents {
			if parent.Equal(candidate) {
				related = true
				break
			}
			for _, pair := range [][2]*externalapi.DomainHash{{parent, candidate}, {candidate, parent}} {
				isAncestor, err := miner.DAGTopologyManager().IsAncestorOf(stagingArea, pair[0], pair[1])
				if err != nil {
					t.Fatalf("IsAncestorOf: %+v", err)
				}
				related = related || isAncestor
			}
		}
		if !related {
			parents = append(parents, candidate)
		}
	}
	return parents
}

// outpointInPast reports whether a block whose past differs from virtual's by pastDiff holds the coin.
func outpointInPast(t *testing.T, tc testapi.TestConsensus, pastDiff externalapi.UTXODiff,
	outpoint *externalapi.DomainOutpoint,
) bool {
	t.Helper()
	if pastDiff.ToAdd().Contains(outpoint) {
		return true
	}
	if pastDiff.ToRemove().Contains(outpoint) {
		return false
	}
	has, err := tc.ConsensusStateStore().HasUTXOByOutpoint(tc.DatabaseContext(), model.NewStagingArea(), outpoint)
	if err != nil {
		t.Fatalf("HasUTXOByOutpoint: %+v", err)
	}
	return has
}

// resolvedVerdicts resolves every block's UTXO status on tc without committing anything, the way a
// node does when the block becomes a chain candidate. Blocks a node never had to resolve stay
// StatusUTXOPendingVerification in its store, which differs legitimately between arrival orders; the
// verdict it reaches when it does resolve them must not.
func resolvedVerdicts(t *testing.T, tc testapi.TestConsensus, blocks []*externalapi.DomainBlock,
) map[externalapi.DomainHash]externalapi.BlockStatus {
	t.Helper()
	verdicts := make(map[externalapi.DomainHash]externalapi.BlockStatus, len(blocks))
	for _, block := range blocks {
		hash := consensushashing.BlockHash(block)
		status, err := tc.ConsensusStateManager().ResolveBlockStatusTest(model.NewStagingArea(), hash, false)
		if err != nil {
			t.Fatalf("ResolveBlockStatus %s: %+v", hash, err)
		}
		verdicts[*hash] = status
	}
	return verdicts
}

// virtualUTXOSetHash hashes every entry of virtual's UTXO set, stamps included.
func virtualUTXOSetHash(t *testing.T, tc testapi.TestConsensus) *externalapi.DomainHash {
	t.Helper()
	iterator, err := tc.ConsensusStateStore().VirtualUTXOSetIterator(tc.DatabaseContext(), model.NewStagingArea())
	if err != nil {
		t.Fatalf("VirtualUTXOSetIterator: %+v", err)
	}
	defer iterator.Close()
	ms := multiset.New()
	for ok := iterator.First(); ok; ok = iterator.Next() {
		outpoint, entry, err := iterator.Get()
		if err != nil {
			t.Fatalf("iterator.Get: %+v", err)
		}
		serialized, err := utxo.SerializeUTXO(entry, outpoint)
		if err != nil {
			t.Fatalf("SerializeUTXO: %+v", err)
		}
		ms.Add(serialized)
	}
	return ms.Hash()
}

// randomTopologicalOrder returns blocks in a random order in which every block follows its parents.
func randomTopologicalOrder(blocks []*externalapi.DomainBlock, rng *rand.Rand) []*externalapi.DomainBlock {
	inSet := make(map[externalapi.DomainHash]*externalapi.DomainBlock, len(blocks))
	for _, block := range blocks {
		inSet[*consensushashing.BlockHash(block)] = block
	}
	placed := make(map[externalapi.DomainHash]struct{}, len(blocks))
	order := make([]*externalapi.DomainBlock, 0, len(blocks))
	for len(order) < len(blocks) {
		var ready []*externalapi.DomainBlock
		for _, block := range blocks {
			hash := *consensushashing.BlockHash(block)
			if _, done := placed[hash]; done {
				continue
			}
			parentsPlaced := true
			for _, parent := range block.Header.DirectParents() {
				if _, known := inSet[*parent]; !known {
					continue
				}
				if _, done := placed[*parent]; !done {
					parentsPlaced = false
					break
				}
			}
			if parentsPlaced {
				ready = append(ready, block)
			}
		}
		next := ready[rng.Intn(len(ready))]
		placed[*consensushashing.BlockHash(next)] = struct{}{}
		order = append(order, next)
	}
	return order
}

// describeDAGShape reports how much of what this test exists for the generated DAG holds: transactions
// carried by more than one block (merged on more than one branch), merging blocks, and red blocks.
// A DAG with none of these would pass trivially.
func describeDAGShape(t *testing.T, tc testapi.TestConsensus, blocks []*externalapi.DomainBlock) string {
	t.Helper()
	carriers := make(map[externalapi.DomainTransactionID]int)
	merging, reds, largestMergeSet := 0, 0, 0
	for _, block := range blocks {
		for _, transaction := range block.Transactions[1:] {
			carriers[*consensushashing.TransactionID(transaction)]++
		}
		ghostdagData, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), model.NewStagingArea(),
			consensushashing.BlockHash(block), false)
		if err != nil {
			t.Fatalf("GHOSTDAGData: %+v", err)
		}
		mergeSetSize := len(ghostdagData.MergeSetBlues()) + len(ghostdagData.MergeSetReds())
		if mergeSetSize > 1 {
			merging++
		}
		largestMergeSet = max(largestMergeSet, mergeSetSize)
		reds += len(ghostdagData.MergeSetReds())
	}
	sharedTransactions := 0
	for _, count := range carriers {
		if count > 1 {
			sharedTransactions++
		}
	}
	return fmt.Sprintf("%d transactions, %d carried by several blocks, %d merging blocks (largest merge "+
		"set %d), %d reds", len(carriers), sharedTransactions, merging, largestMergeSet, reds)
}

// firstGHOSTDAGDifference compares what two nodes computed for every block's header: the selected
// parent (whose coinbase is the only one the block accepts), the blue/red split and order of the
// merge set, DynamicK and blue work. All of it is a function of the block's past and must be equal
// on every node; a block's UTXO commitment is built from it. It returns "" when they agree.
func firstGHOSTDAGDifference(t *testing.T, a, b testapi.TestConsensus, blocks []*externalapi.DomainBlock) string {
	t.Helper()
	for _, block := range blocks {
		hash := consensushashing.BlockHash(block)
		dataA, err := a.GHOSTDAGDataStore().Get(a.DatabaseContext(), model.NewStagingArea(), hash, false)
		if err != nil {
			t.Fatalf("GHOSTDAGData %s: %+v", hash, err)
		}
		dataB, err := b.GHOSTDAGDataStore().Get(b.DatabaseContext(), model.NewStagingArea(), hash, false)
		if err != nil {
			t.Fatalf("GHOSTDAGData %s: %+v", hash, err)
		}
		describe := func(data *externalapi.BlockGHOSTDAGData) string {
			return fmt.Sprintf("selected parent %s, blues %v, reds %v, DynamicK %d, blue work %s",
				data.SelectedParent(), data.MergeSetBlues(), data.MergeSetReds(), data.DynamicK(), data.BlueWork())
		}
		if describe(dataA) != describe(dataB) {
			return fmt.Sprintf("block %s has different GHOSTDAG data on two nodes:\n  miner: %s\n  peer:  %s",
				hash, describe(dataA), describe(dataB))
		}
	}
	return ""
}
