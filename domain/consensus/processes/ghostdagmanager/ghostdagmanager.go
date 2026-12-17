package ghostdagmanager

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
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

	// windowTopologyCache caches complete DAGKnight rank-window topologies keyed by a canonical
	// representation of (window genesis g, window block set). It is populated inside
	// dagKnightChainParentWithWindowIndex and cleared at the start of every virtual resolution
	// (ClearWindowTopologyCache), so it is scoped to a single resolution and can never serve a topology
	// built over stale or reorged data. A topology is a pure function of immutable committed blocks, so a
	// cache hit returns exactly the topology a fresh build would produce.
	windowTopologyCache map[string]*windowTopology

	// persistentLCACache caches latestCommonChainAncestor results for pairs of blocks that both have
	// committed GHOSTDAG data. A committed block's selectedParent is immutable, so the LCA of two
	// committed blocks is fixed forever. The cache is bounded (FIFO eviction) and thread-safe. It is
	// never consulted for virtual blocks or blocks without committed GHOSTDAG data, so it can never
	// serve stale entries across staging or reorgs.
	persistentLCACache *boundedLCACache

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
		windowTopologyCache:         make(map[string]*windowTopology),
		persistentLCACache:          newBoundedLCACache(10000),
		useIncrementalCalculateRank: true,
	}
}

// ClearWindowTopologyCache drops all cached rank-window topologies. Called at the start of each virtual
// resolution so the cache is scoped to a single resolution.
func (gm *ghostdagManager) ClearWindowTopologyCache() {
	gm.windowTopologyCache = make(map[string]*windowTopology)
}

// ClearPersistentLCACache drops all cached latestCommonChainAncestor results. Called when committed
// GHOSTDAG data may have changed (e.g., after a reorg that replaces committed blocks), so no stale
// LCA entry is ever served.
func (gm *ghostdagManager) ClearPersistentLCACache() {
	gm.persistentLCACache.clear()
}

// SetDAGTraversalManager sets the DAG traversal manager for this ghostdag manager
func (gm *ghostdagManager) SetDAGTraversalManager(dagTraversalManager model.DAGTraversalManager) {
	gm.dagTraversalManager = dagTraversalManager
}
