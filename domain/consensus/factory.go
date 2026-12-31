package consensus

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/blockwindowheapslicestore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/daawindowstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/mergedepthrootstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/blockparentbuilder"
	parentssanager "github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/parentsmanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/pruningproofmanager"
	"github.com/QuantumDAG/QDAG/v2/util/staging"
	"github.com/pkg/errors"

	"github.com/QuantumDAG/QDAG/v2/domain/prefixmanager/prefix"
	"github.com/QuantumDAG/QDAG/v2/util/txmass"

	consensusdatabase "github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/acceptancedatastore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/blockheaderstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/blockrelationstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/blockstatusstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/blockstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/consensusstatestore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/daablocksstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/finalitystore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/ghostdagdatastore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/headersselectedchainstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/headersselectedtipstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/multisetstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/pruningstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/reachabilitydatastore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/utxodiffstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/blockbuilder"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/blockprocessor"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/blockvalidator"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/coinbasemanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/consensusstatemanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/dagtopologymanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/dagtraversalmanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/difficultymanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/finalitymanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/ghostdagmanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/headersselectedtipmanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/mergedepthmanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/pastmediantimemanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/pruningmanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/reachabilitymanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/syncmanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/transactionvalidator"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	infrastructuredatabase "github.com/QuantumDAG/QDAG/v2/infrastructure/db/database"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database/ldb"
)

const (
	defaultTestLeveldbCacheSizeMiB = 8
	defaultPreallocateCaches       = true
	defaultTestPreallocateCaches   = false
)

// Config is the full config required to run consensus
type Config struct {
	pruningJournalTestConfig
	dagconfig.Params
	// IsArchival tells the consensus if it should not prune old blocks
	IsArchival bool
	// EnableSanityCheckPruningUTXOSet checks the full pruning point utxo set against the commitment at every pruning movement
	EnableSanityCheckPruningUTXOSet bool
	// EnableUTXODebugDiagnostics runs the expensive [UTXO-DEBUG] startup self-consistency checks
	// (VerifyCurrentPruningPointUTXOSet, FindAndReproduceRootDisqualification) - each pass can take
	// 15-20+ minutes on a mature chain. Off by default; only for actively investigating a UTXO
	// commitment mismatch.
	EnableUTXODebugDiagnostics bool
	// RepairBlockStatuses re-marks every block that is neither invalid nor header-only as UTXO-valid
	// at startup, to get a node that has disqualified its whole chain back to a state where it can
	// process blocks again. It walks every block in the store with the status cache cleared and
	// commits each changed status on its own, which on a mature or archival node takes long enough
	// that the node does not reach the point of listening for RPC - so it is a recovery step to ask
	// for, not something to pay for on every boot.
	RepairBlockStatuses bool
	// RepairMissingMultisets marks StatusUTXOPendingVerification any StatusUTXOValid block reachable
	// from a virtual tip that has no stored multiset - the state RepairBlockStatuses (or a past
	// incident of the same shape) can leave behind - so the normal resolve path re-derives a real
	// diff and multiset for it. Needed to recover a node stuck unable to build any further block
	// template ("Multiset <hash> does not exist in db") because virtual's own selected parent is one
	// of these blocks. A recovery step to ask for, like RepairBlockStatuses, not something to run on
	// every boot.
	RepairMissingMultisets bool
	// DeferPruningPointUTXOSetUpdate makes ValidateAndInsertBlock return as soon as a block that moves the pruning
	// point is committed, leaving the pruning point UTXO set update to Consensus.UpdatePruningPointIfRequired, which
	// the node's block relay and RPC submission call after announcing the block, and IBD after inserting it. Without
	// it the update runs inside ValidateAndInsertBlock, as for tools and tests that use the consensus directly.
	// Trusted-data insertion runs it itself either way.
	DeferPruningPointUTXOSetUpdate bool
	// OnPruningPointUTXOSetMismatch is called, with DeferPruningPointUTXOSetUpdate, when the pruning point UTXO set
	// does not match the commitment in the pruning point's header, after the diagnostic is logged. It must stop the
	// node. Without it the check panics instead.
	OnPruningPointUTXOSetMismatch func(err error)
	// PruningJournalDiskFloorBytes and PruningJournalDiskMargin declare the free space
	// the pruning point UTXO journal requires before each write: floor + margin x the
	// estimated remaining job bytes. PruningJournalSealedDiskFloorBytes alone applies once
	// a job is sealed. Zero selects the defaults in pruningstore.JournalDiskPolicy.
	PruningJournalDiskFloorBytes       uint64
	PruningJournalDiskMargin           uint64
	PruningJournalSealedDiskFloorBytes uint64
	// PruningDiagnostics logs owner lock holds and journal/deletion phase durations.
	PruningDiagnostics bool

	SkipAddingGenesis bool

	// DeletionDepth specifies the depth for block deletion during pruning
	DeletionDepth uint64

	// DataRetentionDuration specifies the minimum duration of chain data to keep
	// before allowing pruning deletion. Zero means prune immediately as normal.
	DataRetentionDuration time.Duration

	// PruningInterval specifies the minimum duration between pruning deletions.
	// Zero means prune at every pruning point update as normal.
	PruningInterval time.Duration

	// PastMedianTimeValidationTolerance is the tolerance in milliseconds for past median time validation
	PastMedianTimeValidationTolerance int

	// MaxConsecutiveDisqualifiedBlocks is how many blocks in a row may come out of a virtual-updating
	// insertion as StatusDisqualifiedFromChain before OnDisqualifiedBlockStreak is called. Zero
	// disables the check.
	MaxConsecutiveDisqualifiedBlocks int
	// OnDisqualifiedBlockStreak is called once, under the consensus lock, when the streak reaches
	// MaxConsecutiveDisqualifiedBlocks. It must not block or call back into consensus.
	OnDisqualifiedBlockStreak func(streak int, lastBlock *externalapi.DomainHash)
	// OnDisqualification is called, under the consensus lock, every time a block is disqualified from
	// the chain - by failing UTXO verification itself or by inheriting its selected parent's
	// disqualification - with a human-readable reason. Nil disables it. It is a report, not a veto:
	// when it returns, the disqualification is committed. A root disqualification is reported before
	// its staging area is committed; with separate staging areas per block (RestorePastUTXOSetIterator,
	// RepairBlockStatuses) an inherited one is reported once per resolution, after every cascaded block
	// but the tip has already been committed.
	OnDisqualification func(blockHash *externalapi.DomainHash, reason string)
	// OnUTXOCommitmentMismatch, when set, replaces disqualification for a block whose computed UTXO
	// multiset does not match its header's UTXOCommitment: it is called under the consensus lock with
	// the disqualification report, no status, multiset or diff is committed for the block, and the
	// resolving call fails with consensusstatemanager.ErrHaltedOnUTXOCommitmentMismatch, which is not a
	// RuleError. It must stop the node. Other UTXO verification failures still disqualify the block.
	OnUTXOCommitmentMismatch func(blockHash *externalapi.DomainHash, report string)
}

// Factory instantiates new Consensuses
type Factory interface {
	NewConsensus(config *Config, db infrastructuredatabase.Database, dbPrefix *prefix.Prefix,
		consensusEventsChan chan externalapi.ConsensusEvent) (
		externalapi.Consensus, bool, error)
	NewTestConsensus(config *Config, testName string) (
		tc testapi.TestConsensus, teardown func(keepDataDir bool), err error)

	SetTestDataDir(dataDir string)
	SetTestGHOSTDAGManager(ghostdagConstructor GHOSTDAGManagerConstructor)
	SetTestLevelDBCacheSize(cacheSizeMiB int)
	SetTestPreAllocateCache(preallocateCaches bool)
	SetTestPastMedianTimeManager(medianTimeConstructor PastMedianTimeManagerConstructor)
	SetTestDifficultyManager(difficultyConstructor DifficultyManagerConstructor)
}

type factory struct {
	dataDir                  string
	ghostdagConstructor      GHOSTDAGManagerConstructor
	pastMedianTimeConsructor PastMedianTimeManagerConstructor
	difficultyConstructor    DifficultyManagerConstructor
	cacheSizeMiB             *int
	preallocateCaches        *bool
}

// NewFactory creates a new Consensus factory
func NewFactory() Factory {
	return &factory{
		ghostdagConstructor:      ghostdagmanager.New,
		pastMedianTimeConsructor: pastmediantimemanager.New,
		difficultyConstructor:    difficultymanager.New,
	}
}

// NewConsensus instantiates a new Consensus
func (f *factory) NewConsensus(config *Config, db infrastructuredatabase.Database, dbPrefix *prefix.Prefix,
	consensusEventsChan chan externalapi.ConsensusEvent) (
	consensusInstance externalapi.Consensus, shouldMigrate bool, err error,
) {
	dbManager := consensusdatabase.New(db)
	prefixBucket := consensusdatabase.MakeBucket(dbPrefix.Serialize())

	largeCacheDivisor := parseLargeCacheDivisor(os.Getenv("QDAG_LARGE_CACHE_DIVISOR"))

	pruningDepth := config.PruningDepth()
	if pruningDepth > uint64(math.MaxInt) {
		panic("PruningDepth overflows int")
	}
	pruningWindowSizeForCaches := int(pruningDepth) / largeCacheDivisor

	finalityDepth := config.FinalityDepth()
	if finalityDepth > uint64(math.MaxInt) {
		panic("FinalityDepth overflows int")
	}
	finalityWindowSizeForCaches := int(finalityDepth) / largeCacheDivisor
	// This is used for caches that are used as part of deletePastBlocks that need to traverse until
	// the previous pruning point.
	pruningWindowSizePlusFinalityDepthForCache := int(pruningWindowSizeForCaches + finalityWindowSizeForCaches)
	log.Infof("Largest cache sizes %d, %d, %d", finalityWindowSizeForCaches, pruningWindowSizeForCaches, pruningWindowSizePlusFinalityDepthForCache)

	var preallocateCaches bool
	if f.preallocateCaches != nil {
		preallocateCaches = *f.preallocateCaches
	} else {
		preallocateCaches = defaultPreallocateCaches
	}

	// Data Structures
	mergeDepthRootStore := mergedepthrootstore.New(prefixBucket, 50_000, preallocateCaches)
	daaWindowStore := daawindowstore.New(prefixBucket, 50_000, preallocateCaches)
	blockCacheBytes := parseBlockCacheBytes(os.Getenv("QDAG_BLOCK_CACHE_MB"))
	blockStore, err := blockstore.New(dbManager, prefixBucket, 50_000, blockCacheBytes, preallocateCaches)
	if err != nil {
		return nil, false, err
	}
	acceptanceDataStore := acceptancedatastore.New(prefixBucket, blockStore, 50_000, acceptanceDataCacheBytes, preallocateCaches)
	blockHeaderStore, err := blockheaderstore.New(dbManager, prefixBucket, 50_000, preallocateCaches)
	if err != nil {
		return nil, false, err
	}

	blockStatusStore := blockstatusstore.New(prefixBucket, pruningWindowSizePlusFinalityDepthForCache, preallocateCaches)
	multisetStore := multisetstore.New(prefixBucket, 50_000, preallocateCaches)
	pruningStore := pruningstore.New(prefixBucket, 2, preallocateCaches)
	utxoDiffCacheBytes := parseCacheBytes(os.Getenv("QDAG_UTXO_DIFF_CACHE_MB"), defaultUTXODiffCacheMB)
	utxoDiffStore := utxodiffstore.New(prefixBucket, 500_000, utxoDiffCacheBytes, preallocateCaches)
	consensusStateStore := consensusstatestore.New(prefixBucket, 500_000, preallocateCaches)

	headersSelectedTipStore := headersselectedtipstore.New(prefixBucket)
	finalityStore := finalitystore.New(prefixBucket, 50_000, preallocateCaches)
	headersSelectedChainStore := headersselectedchainstore.New(prefixBucket, pruningWindowSizeForCaches, preallocateCaches)
	daaBlocksStore := daablocksstore.New(prefixBucket, pruningWindowSizeForCaches, finalityWindowSizeForCaches, preallocateCaches)
	windowHeapSliceStore := blockwindowheapslicestore.New(windowHeapSliceCacheSize, preallocateCaches)

	newReachabilityDataStore := reachabilitydatastore.New(prefixBucket, pruningWindowSizePlusFinalityDepthForCache*2, preallocateCaches)
	blockRelationStores, reachabilityDataStores, ghostdagDataStores := dagStores(config, prefixBucket, pruningWindowSizePlusFinalityDepthForCache, pruningWindowSizeForCaches, preallocateCaches)
	oldReachabilityManager := reachabilitymanager.New(
		dbManager,
		ghostdagDataStores[0],
		reachabilityDataStores[0])
	isOldReachabilityInitialized, err := reachabilityDataStores[0].HasReachabilityData(dbManager, model.NewStagingArea(), model.VirtualGenesisBlockHash)
	if err != nil {
		return nil, false, err
	}

	newReachabilityManager := reachabilitymanager.New(
		dbManager,
		ghostdagDataStores[0],
		newReachabilityDataStore)
	reachabilityManager := newReachabilityManager
	if isOldReachabilityInitialized {
		reachabilityManager = oldReachabilityManager
	} else {
		for i := range reachabilityDataStores {
			reachabilityDataStores[i] = newReachabilityDataStore
		}
	}
	reachabilityDataStore := reachabilityDataStores[0]

	dagTopologyManagers, ghostdagManagers, dagTraversalManagers := f.dagProcesses(config, dbManager, blockHeaderStore, daaWindowStore, windowHeapSliceStore, blockRelationStores, reachabilityDataStores, ghostdagDataStores, consensusStateStore, daaBlocksStore, isOldReachabilityInitialized)

	blockRelationStore := blockRelationStores[0]

	ghostdagDataStore := ghostdagDataStores[0]

	dagTopologyManager := dagTopologyManagers[0]
	ghostdagManager := ghostdagManagers[0]
	dagTraversalManager := dagTraversalManagers[0]
	// Processes
	parentsManager := parentssanager.New(config.GenesisHash, config.MaxBlockLevel)

	txMassCalculator := txmass.NewCalculator(config.MassPerTxByte, config.MassPerScriptPubKeyByte, config.MassPerSigOp)

	pastMedianTimeManager := f.pastMedianTimeConsructor(
		config.TimestampDeviationTolerance,
		dbManager,
		dagTraversalManager,
		blockHeaderStore,
		ghostdagDataStore,
		config.GenesisHash)
	transactionValidator := transactionvalidator.New(config.BlockCoinbaseMaturity,
		config.EnableNonNativeSubnetworks,
		config.MaxCoinbasePayloadLength,
		config.MergeSetSizeLimit,
		config.CoinbasePayloadScriptPublicKeyMaxLength,
		dbManager,
		pastMedianTimeManager,
		ghostdagDataStore,
		daaBlocksStore,
		txMassCalculator,
		&config.Params)
	difficultyManager := f.difficultyConstructor(
		dbManager,
		ghostdagManager,
		ghostdagDataStore,
		blockHeaderStore,
		daaBlocksStore,
		dagTopologyManager,
		dagTraversalManager,
		config.PowMax,
		config.DifficultyAdjustmentWindowSize,
		config.DisableDifficultyAdjustment,
		config.TargetTimePerBlock,
		config.GenesisHash,
		config.GenesisBlock.Header.Bits())
	coinbaseManager := coinbasemanager.New(
		dbManager,
		config.SubsidyGenesisReward,
		config.PreDeflationaryPhaseBaseSubsidy,
		config.CoinbasePayloadScriptPublicKeyMaxLength,
		config.GenesisHash,
		config.DeflationaryPhaseDaaScore,
		config.DeflationaryPhaseBaseSubsidy,
		config.DeflationaryPhaseCurveFactor,
		config.TargetTimePerBlock,
		config.SubsidyPerSecondByYear,

		dagTraversalManager,
		ghostdagDataStore,
		acceptanceDataStore,
		daaBlocksStore,
		blockStore,
		pruningStore,
		blockHeaderStore)
	headerTipsManager := headersselectedtipmanager.New(dbManager, dagTopologyManager, dagTraversalManager,
		ghostdagManager, headersSelectedTipStore, headersSelectedChainStore)
	genesisHash := config.GenesisHash

	finalityManager := finalitymanager.New(
		dbManager,
		dagTopologyManager,
		finalityStore,
		ghostdagDataStore,
		pruningStore,
		headersSelectedTipStore,
		daaBlocksStore,
		genesisHash,
		config.FinalityDepth())
	mergeDepthManager := mergedepthmanager.New(
		dbManager,
		dagTopologyManager,
		dagTraversalManager,
		finalityManager,
		genesisHash,
		config.MergeDepth,
		ghostdagDataStore,
		mergeDepthRootStore,
		daaBlocksStore,
		pruningStore,
		finalityStore)
	consensusStateManager, err := consensusstatemanager.New(
		dbManager,
		config.MaxBlockParents,
		config.MergeSetSizeLimit,
		genesisHash,

		ghostdagManager,
		dagTopologyManager,
		dagTraversalManager,
		pastMedianTimeManager,
		transactionValidator,
		coinbaseManager,
		mergeDepthManager,
		finalityManager,
		difficultyManager,

		blockStatusStore,
		ghostdagDataStore,
		consensusStateStore,
		multisetStore,
		blockStore,
		utxoDiffStore,
		blockRelationStore,
		acceptanceDataStore,
		blockHeaderStore,
		headersSelectedTipStore,
		pruningStore,
		daaBlocksStore,
		finalityStore,
		headersSelectedChainStore,
		mergeDepthRootStore,
		windowHeapSliceStore,
		5000,
		config.EnableSanityCheckPruningUTXOSet,
		config.OnDisqualification,
		config.OnUTXOCommitmentMismatch)
	if err != nil {
		return nil, false, err
	}

	var c *consensus
	var requestPruningPointUTXOSetScan func()
	if config.DeferPruningPointUTXOSetUpdate {
		requestPruningPointUTXOSetScan = func() { c.requestPruningPointUTXOSetScan() }
	}

	pruningManager := pruningmanager.New(
		dbManager,
		dagTraversalManager,
		dagTopologyManager,
		consensusStateManager,
		finalityManager,

		consensusStateStore,
		ghostdagDataStore,
		pruningStore,
		blockStatusStore,
		headersSelectedTipStore,
		multisetStore,
		acceptanceDataStore,
		blockStore,
		blockHeaderStore,
		utxoDiffStore,
		daaBlocksStore,
		reachabilityDataStore,
		daaWindowStore,

		config.IsArchival,
		genesisHash,
		config.FinalityDepth(),
		config.PruningDepth(),
		config.DeletionDepth,
		config.DataRetentionDuration,
		config.PruningInterval,
		config.EnableSanityCheckPruningUTXOSet,
		requestPruningPointUTXOSetScan,
		config.K,
		config.DifficultyAdjustmentWindowSize,
		config.TargetTimePerBlock,
	)

	blockParentBuilder := blockparentbuilder.New(
		dbManager,
		blockHeaderStore,
		blockStatusStore,
		dagTopologyManager,
		parentsManager,
		consensusStateManager,
		reachabilityDataStore,
		pruningStore,

		config.GenesisHash,
		config.MaxBlockLevel,
	)

	blockValidator := blockvalidator.New(
		config.PowMax,
		config.SkipProofOfWork,
		genesisHash,
		config.EnableNonNativeSubnetworks,
		config.MaxBlockMass,
		config.MergeSetSizeLimit,
		config.MaxBlockParents,
		config.TimestampDeviationTolerance,
		config.TargetTimePerBlock,
		config.MaxBlockLevel,
		config.PastMedianTimeValidationTolerance,

		dbManager,
		difficultyManager,
		pastMedianTimeManager,
		transactionValidator,
		ghostdagManagers,
		dagTopologyManagers,
		dagTraversalManager,
		coinbaseManager,
		mergeDepthManager,
		reachabilityManager,
		finalityManager,
		blockParentBuilder,
		pruningManager,
		parentsManager,

		pruningStore,
		blockStore,
		ghostdagDataStores,
		blockHeaderStore,
		blockStatusStore,
		reachabilityDataStore,
		consensusStateStore,
		daaBlocksStore,

		txMassCalculator,
	)

	syncManager := syncmanager.New(
		dbManager,
		genesisHash,
		config.MergeSetSizeLimit,
		dagTraversalManager,
		dagTopologyManager,
		ghostdagManager,
		pruningManager,

		ghostdagDataStore,
		blockStatusStore,
		blockHeaderStore,
		blockStore,
		pruningStore,
		headersSelectedChainStore)

	blockBuilder := blockbuilder.New(
		dbManager,
		genesisHash,

		difficultyManager,
		pastMedianTimeManager,
		coinbaseManager,
		consensusStateManager,
		ghostdagManager,
		transactionValidator,
		finalityManager,
		blockParentBuilder,
		pruningManager,

		acceptanceDataStore,
		blockRelationStore,
		multisetStore,
		ghostdagDataStore,
		daaBlocksStore,
	)

	blockProcessor := blockprocessor.New(
		genesisHash,
		config.TargetTimePerBlock,
		config.MaxBlockLevel,
		dbManager,
		consensusStateManager,
		pruningManager,
		blockValidator,
		dagTopologyManager,
		reachabilityManager,
		difficultyManager,
		pastMedianTimeManager,
		coinbaseManager,
		headerTipsManager,
		syncManager,

		acceptanceDataStore,
		blockStore,
		blockStatusStore,
		blockRelationStore,
		multisetStore,
		ghostdagDataStore,
		consensusStateStore,
		pruningStore,
		reachabilityDataStore,
		utxoDiffStore,
		blockHeaderStore,
		headersSelectedTipStore,
		finalityStore,
		headersSelectedChainStore,
		daaBlocksStore,
		daaWindowStore)

	pruningProofManager := pruningproofmanager.New(
		dbManager,
		dagTopologyManagers,
		ghostdagManagers,
		reachabilityManager,
		dagTraversalManagers,
		parentsManager,
		pruningManager,

		ghostdagDataStores,
		pruningStore,
		blockHeaderStore,
		blockStatusStore,
		finalityStore,
		consensusStateStore,
		blockRelationStore,
		reachabilityDataStore,

		genesisHash,
		config.K,
		config.PruningProofM,
		config.MaxBlockLevel,
		config.MergeSetSizeLimit,
		config.PowMax,
		config.SkipProofOfWork,
	)

	c = &consensus{
		lock:            &sync.Mutex{},
		databaseContext: dbManager,
		genesisBlock:    config.GenesisBlock,
		genesisHash:     config.GenesisHash,

		targetTimePerBlock:             config.TargetTimePerBlock,
		difficultyAdjustmentWindowSize: config.DifficultyAdjustmentWindowSize,

		blockProcessor:        blockProcessor,
		blockBuilder:          blockBuilder,
		consensusStateManager: consensusStateManager,
		transactionValidator:  transactionValidator,
		syncManager:           syncManager,
		pastMedianTimeManager: pastMedianTimeManager,
		blockValidator:        blockValidator,
		coinbaseManager:       coinbaseManager,
		dagTopologyManagers:   dagTopologyManagers,
		dagTraversalManager:   dagTraversalManager,
		difficultyManager:     difficultyManager,
		ghostdagManagers:      ghostdagManagers,
		headerTipsManager:     headerTipsManager,
		mergeDepthManager:     mergeDepthManager,
		pruningManager:        pruningManager,
		reachabilityManager:   reachabilityManager,
		finalityManager:       finalityManager,
		pruningProofManager:   pruningProofManager,

		acceptanceDataStore:                 acceptanceDataStore,
		blockStore:                          blockStore,
		blockHeaderStore:                    blockHeaderStore,
		pruningStore:                        pruningStore,
		ghostdagDataStores:                  ghostdagDataStores,
		blockStatusStore:                    blockStatusStore,
		blockRelationStores:                 blockRelationStores,
		consensusStateStore:                 consensusStateStore,
		headersSelectedTipStore:             headersSelectedTipStore,
		multisetStore:                       multisetStore,
		reachabilityDataStore:               reachabilityDataStore,
		utxoDiffStore:                       utxoDiffStore,
		finalityStore:                       finalityStore,
		headersSelectedChainStore:           headersSelectedChainStore,
		daaBlocksStore:                      daaBlocksStore,
		blocksWithTrustedDataDAAWindowStore: daaWindowStore,
		windowHeapSliceStore:                windowHeapSliceStore,

		consensusEventsChan: consensusEventsChan,
		virtualNotUpdated:   true,

		disqualificationStreak: disqualificationStreak{
			threshold: config.MaxConsecutiveDisqualifiedBlocks,
			onReached: config.OnDisqualifiedBlockStreak,
		},

		deferPruningPointUTXOSetUpdate: config.DeferPruningPointUTXOSetUpdate,
		pruningPointUTXOSetScanner: pruningPointUTXOSetScanner{
			requests:   make(chan struct{}, 1),
			onMismatch: config.OnPruningPointUTXOSetMismatch,
		},
		historyDeletionOwner: historyDeletionOwner{requests: make(chan struct{}, 1)},
	}

	if isOldReachabilityInitialized {
		return c, true, nil
	}

	err = c.Init(config.SkipAddingGenesis)
	if err != nil {
		return nil, false, err
	}

	err = consensusStateManager.RecoverUTXOIfRequired()
	if err != nil {
		return nil, false, err
	}
	pruningmanager.ConfigurePruningDiagnostics(pruningManager, config.PruningDiagnostics)
	// Install/recover the journal before legacy update, diagnostics or scratch cleanup.
	// Existing legacy pending work is recovered before journal initialization.
	pruningmanager.ConfigurePruningTestHook(pruningManager, config.pruningJournalHook())
	if !config.legacyPruningFixture() {
		err = pruningmanager.ConfigureJournalWorker(pruningManager, prefixBucket, config.pruningJournalHook(),
			pruningstore.JournalDiskPolicy{Floor: config.PruningJournalDiskFloorBytes, Margin: config.PruningJournalDiskMargin,
				SealedFloor: config.PruningJournalSealedDiskFloorBytes})
	}
	if err != nil {
		return nil, false, err
	}
	c.servedUTXOSetCheck.trackGeneration = pruningmanager.JournalActive(pruningManager)
	// Before any update can finish: a finish hands its history deletion job to the owner.
	historyDeletionOwner := false
	historyJobs, err := pruningmanager.ConfigureHistoryJobs(pruningManager)
	if err != nil {
		return nil, false, err
	}
	if historyJobs && config.DeferPruningPointUTXOSetUpdate {
		historyDeletionOwner, err = pruningmanager.ConfigureHistoryDeletionOwner(pruningManager, prefixBucket,
			c.requestHistoryDeletion)
		if err != nil {
			return nil, false, err
		}
	}
	err = pruningManager.ClearImportedPruningPointData()
	if err != nil {
		return nil, false, err
	}
	err = pruningManager.UpdatePruningPointIfRequired()
	if err != nil {
		return nil, false, err
	}

	// Startup integrity check, independent of any in-flight IBD: this node's on-disk pruning point
	// list must start at genesis and run up to its pruning point in blue score order. A node that
	// isn't currently syncing could otherwise run indefinitely on silently corrupted or tampered data
	// without this ever being caught - the same check in ArePruningPointsInValidChain only runs
	// during an active sync. See VerifyPruningPointListOnDisk's comment.
	err = pruningManager.VerifyPruningPointListOnDisk()
	if err != nil {
		return nil, false, err
	}

	// If the virtual moved before shutdown but the pruning point hasn't, we
	// move it if needed.
	stagingArea := model.NewStagingArea()
	err = pruningManager.UpdatePruningPointByVirtual(stagingArea)
	if err != nil {
		return nil, false, err
	}

	err = staging.CommitAllChanges(dbManager, stagingArea)
	if err != nil {
		return nil, false, err
	}

	// If the virtual moved before shutdown but the pruning point hasn't, we
	// move it if needed.
	stagingArea = model.NewStagingArea()
	err = pruningManager.UpdatePruningPointByVirtual(stagingArea)
	if err != nil {
		return nil, false, err
	}

	err = staging.CommitAllChanges(dbManager, stagingArea)
	if err != nil {
		return nil, false, err
	}

	if config.RepairBlockStatuses {
		err = c.RepairBlockStatuses()
		if err != nil {
			return nil, false, err
		}
	}
	if config.RepairMissingMultisets {
		resetCount, err := c.RepairMissingMultisets()
		if err != nil {
			return nil, false, err
		}
		log.Infof("RepairMissingMultisets marked %d block(s) for re-verification", resetCount)
	}
	// c.ReresolveInvalidBlocks()
	// hash, err := externalapi.NewDomainHashFromString("3ba7ac9a1d0f8262ba05e3e5c00fab85ffc9ce9ed8ddfaec6709615af7a6c531")
	// if err != nil {
	// 	return nil, false, err
	// }
	// err = c.CheckMergeSetBluesAndIfBlockExistsInThem(hash)
	// if err != nil {
	// 	return nil, false, err
	// }

	err = pruningManager.UpdatePruningPointIfRequired()
	if err != nil {
		return nil, false, err
	}

	// [UTXO-DEBUG] Gated behind --enable-utxo-debug-diagnostics: each of these can take 15-20+
	// minutes on a mature chain (multiple full UTXO-set scans), and produce the same result on every
	// boot until the underlying data actually changes - not something to run unconditionally on
	// every startup. Only for actively investigating a UTXO commitment mismatch.
	if config.EnableUTXODebugDiagnostics {
		// Startup may have selected another point after initial recovery. Diagnostics
		// must read a fully materialized current set, never the queued predecessor.
		if pruningmanager.JournalActive(pruningManager) {
			if err = pruningManager.ScanPruningPointUTXOSet(context.Background(), c.lock); err != nil {
				return nil, false, err
			}
		}
		// Checks this node's CURRENT pruningPointUTXOSetBucket - what it serves to any syncing peer
		// right now - against its own pruning point's header commitment. See
		// VerifyCurrentPruningPointUTXOSet's comment.
		pruningManager.VerifyCurrentPruningPointUTXOSet()

		// Finds whatever block is the actual root of any already-persisted disqualification cascade
		// and re-resolves it directly, so its original verifyUTXO failure (and diagnostics) fire
		// again even though normal resolution - including a completely fresh IBD run - would just
		// cascade past it silently from here on. See FindAndReproduceRootDisqualification's comment.
		pruningManager.FindAndReproduceRootDisqualification(model.NewStagingArea())
	}

	// History deletion jobs a previous run left: handed to the owner started below, or run here without one, before
	// any background goroutine can take the consensus lock.
	pruningmanager.ResumeHistoryDeletion(pruningManager)

	// Last: the scan reads the pruning point UTXO set without the lock, and nothing above may write it meanwhile. It
	// checks a set the updates above wrote.
	if config.DeferPruningPointUTXOSetUpdate {
		c.startPruningPointUTXOSetScanner()
		// An unfinished journal job is resumed by its owner, never run here: node start
		// does not wait for a derivation, apply or full-set check.
		if pruningmanager.JournalActive(pruningManager) {
			c.requestPruningPointUTXOSetScan()
		}
	}
	if historyDeletionOwner {
		c.startHistoryDeletionOwner()
	}
	return c, false, nil
}

// maxLargeCacheDivisor caps QDAG_LARGE_CACHE_DIVISOR so a typo can't shrink the large caches to nothing.
const maxLargeCacheDivisor = 50

// parseLargeCacheDivisor returns the factor QDAG_LARGE_CACHE_DIVISOR divides the pruning- and
// finality-window cache sizes by: 1 when unset or invalid, otherwise the value capped at
// maxLargeCacheDivisor. The value is used as-is - it once went through a leftover `<< 20` from when
// the variable was a size in MiB, which made any setting divide the caches by over a million.
func parseLargeCacheDivisor(value string) int {
	if value == "" {
		return 1
	}
	divisor, err := strconv.Atoi(value)
	if err != nil || divisor <= 0 {
		return 1
	}
	return min(divisor, maxLargeCacheDivisor)
}

// defaultBlockCacheMB is the default budget of the block store's cache, in MiB of serialized blocks.
// The cache keeps them outside the Go heap (see blockstore), so this memory is not counted toward
// GOMEMLIMIT and costs the garbage collector nothing, but it is still part of the process's resident
// memory. Before ML-DSA-44 the cache's 10,000-block count limit alone kept it near 100 MB; with
// ML-DSA inputs the same count held over 3 GB of decoded blocks on the heap.
const defaultBlockCacheMB = 256

// windowHeapSliceCacheSize is how many window slices blockwindowheapslicestore caches. A block's window
// is built from its selected parent's cached slice (see dagTraversalManager.calculateBlockWindowHeap),
// which in block order is one cached moments earlier; each block caches two, its difficulty window and
// its past median time window, so this covers the last 1,000 blocks, 100 seconds at 10 blocks per
// second. It was 50,000. A difficulty window slice was 5,280 pointers, 42 KB (it is half that now), so a full cache held
// about 2.1 GB of pointer arrays - 1.1 GB on a node under load - that the garbage collector walked on
// every cycle, for slices nothing reads again. A block whose selected parent's slice has been evicted
// rebuilds its window from its selected parent's parent, or by walking down the selected chain; that
// is slower, not different.
const windowHeapSliceCacheSize = 2_000

// acceptanceDataCacheBytes is the budget of the acceptance data store's cache, in bytes of serialized
// acceptance data kept outside the Go heap. Its 1,000-entry count limit was the only bound when the
// cache held decoded values, and that alone came to ~300 MB on an ML-DSA testnet.
const acceptanceDataCacheBytes = 128 << 20

// defaultUTXODiffCacheMB is the default budget of the UTXO diff store's cache, in MiB of decoded
// diffs on the Go heap, as utxodiffstore estimates them. The cache also keeps its 250,000-diff count
// limit, which binds while diffs are small: on a network carrying a few transactions a block,
// 250,000 diffs come to a few hundred MB. Under load the budget binds instead: at 2,500 tx/s it
// holds about 5,500 diffs, nine minutes of chain at 10 blocks a second.
const defaultUTXODiffCacheMB = 1024

// parseBlockCacheBytes returns the block cache budget in bytes from QDAG_BLOCK_CACHE_MB: the default
// when unset or invalid, otherwise the value in MiB.
func parseBlockCacheBytes(value string) int {
	return parseCacheBytes(value, defaultBlockCacheMB)
}

// parseCacheBytes returns a cache budget in bytes from an environment value in MiB: defaultMB when
// the value is unset or invalid.
func parseCacheBytes(value string, defaultMB int) int {
	megabytes, err := strconv.Atoi(value)
	if value == "" || err != nil || megabytes <= 0 {
		megabytes = defaultMB
	}
	return megabytes << 20
}

func (f *factory) NewTestConsensus(config *Config, testName string) (
	tc testapi.TestConsensus, teardown func(keepDataDir bool), err error,
) {
	datadir := f.dataDir
	if datadir == "" {
		// Prefer a repo-local temp dir to avoid relying on system temp space (e.g. /tmp)
		// which can be constrained in CI and containerized environments.
		fallbackBase := filepath.Join(".", ".tmp")
		if mkErr := os.MkdirAll(fallbackBase, 0o755); mkErr == nil {
			datadir, err = os.MkdirTemp(fallbackBase, testName)
		}
		if err != nil {
			// As a last resort, fall back to the system temp directory.
			datadir, err = os.MkdirTemp("", testName)
			if err != nil {
				return nil, nil, err
			}
		}
	}
	var cacheSizeMiB int
	if f.cacheSizeMiB != nil {
		cacheSizeMiB = *f.cacheSizeMiB
	} else {
		cacheSizeMiB = defaultTestLeveldbCacheSizeMiB
	}
	if f.preallocateCaches == nil {
		f.SetTestPreAllocateCache(defaultTestPreallocateCaches)
	}
	db, err := ldb.NewLevelDB(datadir, cacheSizeMiB)
	if err != nil {
		return nil, nil, err
	}

	testConsensusDBPrefix := &prefix.Prefix{}
	consensusAsInterface, shouldMigrate, err := f.NewConsensus(config, db, testConsensusDBPrefix, nil)
	if err != nil {
		return nil, nil, err
	}

	if shouldMigrate {
		return nil, nil, errors.Errorf("A fresh consensus should never return shouldMigrate=true")
	}

	consensusAsImplementation := consensusAsInterface.(*consensus)
	testConsensusStateManager := consensusstatemanager.NewTestConsensusStateManager(consensusAsImplementation.consensusStateManager)
	testTransactionValidator := transactionvalidator.NewTestTransactionValidator(consensusAsImplementation.transactionValidator)

	tstConsensus := &testConsensus{
		dagParams:                 &config.Params,
		consensus:                 consensusAsImplementation,
		database:                  db,
		testConsensusStateManager: testConsensusStateManager,
		testReachabilityManager: reachabilitymanager.NewTestReachabilityManager(consensusAsImplementation.
			reachabilityManager),
		testTransactionValidator: testTransactionValidator,
	}
	tstConsensus.testBlockBuilder = blockbuilder.NewTestBlockBuilder(consensusAsImplementation.blockBuilder, tstConsensus)
	teardown = func(keepDataDir bool) {
		consensusAsInterface.Close()
		db.Close()
		if !keepDataDir {
			err := os.RemoveAll(datadir)
			if err != nil {
				log.Errorf("Error removing data directory for test consensus: %s", err)
			}
		}
	}
	return tstConsensus, teardown, nil
}

func (f *factory) SetTestDataDir(dataDir string) {
	f.dataDir = dataDir
}

func (f *factory) SetTestGHOSTDAGManager(ghostdagConstructor GHOSTDAGManagerConstructor) {
	f.ghostdagConstructor = ghostdagConstructor
}

func (f *factory) SetTestPastMedianTimeManager(medianTimeConstructor PastMedianTimeManagerConstructor) {
	f.pastMedianTimeConsructor = medianTimeConstructor
}

// SetTestDifficultyManager is a setter for the difficultyManager field on the factory.
func (f *factory) SetTestDifficultyManager(difficultyConstructor DifficultyManagerConstructor) {
	f.difficultyConstructor = difficultyConstructor
}

func (f *factory) SetTestLevelDBCacheSize(cacheSizeMiB int) {
	f.cacheSizeMiB = &cacheSizeMiB
}

func (f *factory) SetTestPreAllocateCache(preallocateCaches bool) {
	f.preallocateCaches = &preallocateCaches
}

func dagStores(config *Config,
	prefixBucket model.DBBucket,
	pruningWindowSizePlusFinalityDepthForCache, pruningWindowSizeForCaches int,
	preallocateCaches bool,
) ([]model.BlockRelationStore, []model.ReachabilityDataStore, []model.GHOSTDAGDataStore) {
	blockRelationStores := make([]model.BlockRelationStore, config.MaxBlockLevel+1)
	reachabilityDataStores := make([]model.ReachabilityDataStore, config.MaxBlockLevel+1)
	ghostdagDataStores := make([]model.GHOSTDAGDataStore, config.MaxBlockLevel+1)

	ghostdagDataCacheSize := max(pruningWindowSizeForCaches*2, config.DifficultyAdjustmentWindowSize)

	for i := 0; i <= config.MaxBlockLevel; i++ {
		prefixBucket := prefixBucket.Bucket([]byte{byte(i)})
		if i == 0 {
			blockRelationStores[i] = blockrelationstore.New(prefixBucket, pruningWindowSizePlusFinalityDepthForCache, preallocateCaches)
			reachabilityDataStores[i] = reachabilitydatastore.New(prefixBucket, pruningWindowSizePlusFinalityDepthForCache*2, preallocateCaches)
			ghostdagDataStores[i] = ghostdagdatastore.New(prefixBucket, ghostdagDataCacheSize, preallocateCaches)
		} else {
			blockRelationStores[i] = blockrelationstore.New(prefixBucket, 1000, false)
			reachabilityDataStores[i] = reachabilitydatastore.New(prefixBucket, pruningWindowSizePlusFinalityDepthForCache, false)
			ghostdagDataStores[i] = ghostdagdatastore.New(prefixBucket, 1000, false)
		}
	}

	return blockRelationStores, reachabilityDataStores, ghostdagDataStores
}

func (f *factory) dagProcesses(config *Config,
	dbManager model.DBManager,
	blockHeaderStore model.BlockHeaderStore,
	daaWindowStore model.BlocksWithTrustedDataDAAWindowStore,
	windowHeapSliceStore model.WindowHeapSliceStore,
	blockRelationStores []model.BlockRelationStore,
	reachabilityDataStores []model.ReachabilityDataStore,
	ghostdagDataStores []model.GHOSTDAGDataStore,
	consensusStateStore model.ConsensusStateStore,
	daaBlocksStore model.DAABlocksStore,
	isOldReachabilityInitialized bool) (
	[]model.DAGTopologyManager,
	[]model.GHOSTDAGManager,
	[]model.DAGTraversalManager,
) {
	reachabilityManagers := make([]model.ReachabilityManager, config.MaxBlockLevel+1)
	dagTopologyManagers := make([]model.DAGTopologyManager, config.MaxBlockLevel+1)
	ghostdagManagers := make([]model.GHOSTDAGManager, config.MaxBlockLevel+1)
	dagTraversalManagers := make([]model.DAGTraversalManager, config.MaxBlockLevel+1)

	newReachabilityManager := reachabilitymanager.New(
		dbManager,
		ghostdagDataStores[0],
		reachabilityDataStores[0])

	for i := 0; i <= config.MaxBlockLevel; i++ {
		if isOldReachabilityInitialized {
			reachabilityManagers[i] = reachabilitymanager.New(
				dbManager,
				ghostdagDataStores[i],
				reachabilityDataStores[i])
		} else {
			reachabilityManagers[i] = newReachabilityManager
		}

		dagTopologyManagers[i] = dagtopologymanager.New(
			dbManager,
			reachabilityManagers[i],
			blockRelationStores[i],
			ghostdagDataStores[i])

		ghostdagManagers[i] = f.ghostdagConstructor(
			dbManager,
			dagTopologyManagers[i],
			dagTraversalManagers[i],
			ghostdagDataStores[i],
			blockHeaderStore,
			consensusStateStore,
			config.K,
			config.GenesisHash)

		dagTraversalManagers[i] = dagtraversalmanager.New(
			dbManager,
			dagTopologyManagers[i],
			ghostdagDataStores[i],
			blockHeaderStore,
			reachabilityManagers[i],
			ghostdagManagers[i],
			daaWindowStore,
			windowHeapSliceStore,
			config.GenesisHash,
			config.DifficultyAdjustmentWindowSize)
		// Set the DAG traversal manager in the ghostdag manager to resolve circular dependency
		ghostdagManagers[i].SetDAGTraversalManager(dagTraversalManagers[i])
	}

	return dagTopologyManagers, ghostdagManagers, dagTraversalManagers
}
