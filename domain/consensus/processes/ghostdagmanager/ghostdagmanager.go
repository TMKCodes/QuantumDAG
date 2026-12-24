package ghostdagmanager

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/util/staging"
)

// ghostdagManager resolves and manages GHOSTDAG block data
type ghostdagManager struct {
	databaseContext     model.DBReader
	dagTopologyManager  model.DAGTopologyManager
	dagTraversalManager model.DAGTraversalManager
	ghostdagDataStore   model.GHOSTDAGDataStore
	headerStore         model.BlockHeaderStore
	consensusStateStore model.ConsensusStateStore

	// k is the network's configured K (dagconfig Params.K). Blocks are not colored with it: each block
	// is colored with its own DAGKnight rank, stored as DynamicK (see GHOSTDAG). k is the colouring k
	// only when that rank saturated - the conflict was too deep for the rank window, so the rank is
	// unknown. Parent selection never reads it.
	k           externalapi.KType
	genesisHash *externalapi.DomainHash

	// windowTopologyCache caches complete DAGKnight rank-window topologies keyed by a digest of
	// (window genesis g, window block set). It is populated inside dagKnightChainParentWithWindowIndex,
	// cleared at the start of every virtual resolution (ClearWindowTopologyCache), and bounded by
	// windowTopologyCacheCapacity in between, since header validation fills it without resolving
	// virtual. A topology is a pure function of immutable blocks, so a cache hit returns exactly the
	// topology a fresh build would produce.
	windowTopologyCache *windowTopologyCache

	// persistentLCACache caches latestCommonChainAncestor results for pairs of blocks that both have
	// committed GHOSTDAG data. The cache is bounded (FIFO eviction) and thread-safe, and is never
	// consulted for virtual blocks or blocks without committed GHOSTDAG data. A committed block's
	// selected parent changes in one place: inserting a block with trusted data replaces the GHOSTDAG
	// data of header-only proof blocks, and consensus clears this cache around that insertion
	// (ClearPersistentLCACache).
	persistentLCACache *boundedLCACache

	// committedChainParentCache keeps ChooseSelectedParentCached's answers, and is cleared with persistentLCACache.
	committedChainParentCache *committedChainParentCache

	// chainParentMemoShardID names the staging-area shard dagKnightChainParent memoizes its answers in (see
	// chainParentMemoShard). Zero, as in managers tests build by hand, turns the memo off.
	chainParentMemoShardID model.StagingShardID

	// useIncrementalCalculateRank selects the incremental k-evaluation path in calculateRank, which
	// precomputes the saturated C_|G|(r) coloring once per representative and binary-searches for the
	// smallest winning k, instead of evaluating every k = 0 .. |G|-1 linearly. It is kept off by
	// default; tests can enable it to compare against the linear path. When false, calculateRank uses
	// the original per-k evaluation.
	useIncrementalCalculateRank bool
}

// New instantiates a new GHOSTDAGManager
func New(
	databaseContext model.DBReader,
	dagTopologyManager model.DAGTopologyManager,
	dagTraversalManager model.DAGTraversalManager,
	ghostdagDataStore model.GHOSTDAGDataStore,
	headerStore model.BlockHeaderStore,
	consensusStateStore model.ConsensusStateStore,
	k externalapi.KType,
	genesisHash *externalapi.DomainHash,
) model.GHOSTDAGManager {
	return &ghostdagManager{
		databaseContext:             databaseContext,
		dagTopologyManager:          dagTopologyManager,
		dagTraversalManager:         dagTraversalManager,
		ghostdagDataStore:           ghostdagDataStore,
		headerStore:                 headerStore,
		consensusStateStore:         consensusStateStore,
		k:                           k,
		genesisHash:                 genesisHash,
		windowTopologyCache:         newWindowTopologyCache(windowTopologyCacheCapacity),
		persistentLCACache:          newBoundedLCACache(10000),
		committedChainParentCache:   newCommittedChainParentCache(committedChainParentCacheCapacity),
		chainParentMemoShardID:      staging.GenerateShardingID(),
		useIncrementalCalculateRank: true,
	}
}

// ClearWindowTopologyCache drops all cached rank-window topologies. Called at the start of each virtual
// resolution so the cache is scoped to a single resolution.
func (gm *ghostdagManager) ClearWindowTopologyCache() {
	gm.windowTopologyCache.clear()
}

// ClearPersistentLCACache drops all cached latestCommonChainAncestor results and chain-parent choices. Consensus calls it before
// and after inserting a block with trusted data, which replaces committed GHOSTDAG data, so no stale
// entry is ever served.
func (gm *ghostdagManager) ClearPersistentLCACache() {
	gm.persistentLCACache.clear()
	gm.committedChainParentCache.clear()
}

// SetDAGTraversalManager sets the DAG traversal manager for this ghostdag manager
func (gm *ghostdagManager) SetDAGTraversalManager(dagTraversalManager model.DAGTraversalManager) {
	gm.dagTraversalManager = dagTraversalManager
}
