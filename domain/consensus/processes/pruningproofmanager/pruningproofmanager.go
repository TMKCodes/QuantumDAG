package pruningproofmanager

import (
	"fmt"
	"math/big"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	consensusDB "github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/blockheaderstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/blockrelationstore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/ghostdagdatastore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/datastructures/reachabilitydatastore"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/dagtopologymanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/dagtraversalmanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/ghostdagmanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/reachabilitymanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/pow"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/util/difficulty"
	"github.com/QuantumDAG/QDAG/v2/util/staging"
	"github.com/pkg/errors"
)

const pruningProofProgressLogInterval = 30 * time.Second

// pruningProofReindexRootUpdateInterval throttles reachability root updates during pruning proof
// validation/reachability building. Updating the root is a performance heuristic, but calling it
// for every processed header is disproportionately expensive during IBD.
//
// Note: This does not change consensus semantics. It only affects how reachability interval
// reindexes are biased.
const pruningProofReindexRootUpdateInterval = 200

// proofHeaderHashBatchSize is how many headers of a proof level are hashed at once. The proof comes from a peer, so
// this is also about how much is hashed in vain when a header is invalid.
const proofHeaderHashBatchSize = 1024

type pruningProofManager struct {
	databaseContext model.DBManager

	dagTopologyManagers  []model.DAGTopologyManager
	ghostdagManagers     []model.GHOSTDAGManager
	reachabilityManager  model.ReachabilityManager
	dagTraversalManagers []model.DAGTraversalManager
	parentsManager       model.ParentsManager
	pruningManager       model.PruningManager

	ghostdagDataStores    []model.GHOSTDAGDataStore
	pruningStore          model.PruningStore
	blockHeaderStore      model.BlockHeaderStore
	blockStatusStore      model.BlockStatusStore
	finalityStore         model.FinalityStore
	consensusStateStore   model.ConsensusStateStore
	blockRelationStore    model.BlockRelationStore
	reachabilityDataStore model.ReachabilityDataStore

	genesisHash   *externalapi.DomainHash
	k             externalapi.KType
	pruningProofM uint64
	maxBlockLevel int
	// mergeSetSizeLimit is how far below depth 2m a proof level starts. See proofRootDepth.
	mergeSetSizeLimit uint64
	powMax            *big.Int
	skipPoW           bool

	cachedPruningPoint *externalapi.DomainHash
	cachedProof        *externalapi.PruningPointProof
}

// New instantiates a new PruningManager
func New(
	databaseContext model.DBManager,

	dagTopologyManagers []model.DAGTopologyManager,
	ghostdagManagers []model.GHOSTDAGManager,
	reachabilityManager model.ReachabilityManager,
	dagTraversalManagers []model.DAGTraversalManager,
	parentsManager model.ParentsManager,
	pruningManager model.PruningManager,

	ghostdagDataStores []model.GHOSTDAGDataStore,
	pruningStore model.PruningStore,
	blockHeaderStore model.BlockHeaderStore,
	blockStatusStore model.BlockStatusStore,
	finalityStore model.FinalityStore,
	consensusStateStore model.ConsensusStateStore,
	blockRelationStore model.BlockRelationStore,
	reachabilityDataStore model.ReachabilityDataStore,

	genesisHash *externalapi.DomainHash,
	k externalapi.KType,
	pruningProofM uint64,
	maxBlockLevel int,
	mergeSetSizeLimit uint64,
	powMax *big.Int,
	skipPoW bool,
) model.PruningProofManager {
	return &pruningProofManager{
		databaseContext:      databaseContext,
		dagTopologyManagers:  dagTopologyManagers,
		ghostdagManagers:     ghostdagManagers,
		reachabilityManager:  reachabilityManager,
		dagTraversalManagers: dagTraversalManagers,
		parentsManager:       parentsManager,
		pruningManager:       pruningManager,

		ghostdagDataStores:    ghostdagDataStores,
		pruningStore:          pruningStore,
		blockHeaderStore:      blockHeaderStore,
		blockStatusStore:      blockStatusStore,
		finalityStore:         finalityStore,
		consensusStateStore:   consensusStateStore,
		blockRelationStore:    blockRelationStore,
		reachabilityDataStore: reachabilityDataStore,

		genesisHash:   genesisHash,
		k:             k,
		pruningProofM: pruningProofM,
		maxBlockLevel: maxBlockLevel,

		mergeSetSizeLimit: mergeSetSizeLimit,
		powMax:            powMax,
		skipPoW:           skipPoW,
	}
}

// proofRootDepth is the blue-score depth at which each level of a built proof starts.
//
// ValidatePruningPointProof asks for 2m blue blocks on a level, counted over the proof alone. The proof
// holds the root's future, so blue blocks in the root's anticone are missing from it, and a proof rooted
// at exactly 2m counts a few short whenever the DAG is wide there. On a young network nearly every block
// is level 0, the widest level, and no higher level makes up for it. The merge set limit is a generous
// allowance for that anticone.
func (ppm *pruningProofManager) proofRootDepth() uint64 {
	return 2*ppm.pruningProofM + ppm.mergeSetSizeLimit
}

// checkProofHeaderProofOfWork checks that a proof header meets the target of its own bits. The proof's
// blue work is computed from those bits, so without this a header could claim any amount of work for free.
func (ppm *pruningProofManager) checkProofHeaderProofOfWork(blockHash *externalapi.DomainHash, header externalapi.BlockHeader) error {
	if ppm.skipPoW || blockHash.Equal(ppm.genesisHash) {
		return nil
	}

	target := difficulty.CompactToBig(header.Bits())
	if target.Sign() <= 0 {
		return errors.Wrapf(ruleerrors.ErrNegativeTarget, "the proof header %s has a target of %064x, which is "+
			"too low", blockHash, target)
	}
	if target.Cmp(ppm.powMax) > 0 {
		return errors.Wrapf(ruleerrors.ErrTargetTooHigh, "the proof header %s has a target of %064x, which is "+
			"higher than the maximum of %064x", blockHash, target, ppm.powMax)
	}

	// The block level check has usually hashed the header already.
	var powValue *big.Int
	if valuer, ok := header.(interface{ ComputedPoWValue() *big.Int }); ok {
		powValue = valuer.ComputedPoWValue()
	}
	if powValue == nil {
		powValue = pow.ProofOfWorkValue(header)
	}
	if powValue.Cmp(target) > 0 {
		return errors.Wrapf(ruleerrors.ErrInvalidPoW, "the proof header %s does not meet its target", blockHash)
	}
	return nil
}

// hashProofHeaders returns the hashes of headers. It also computes their block levels, which the headers keep along
// with the proof of work value: that hash is about half the cost of validating a proof header, and unlike the rest
// it does not depend on the headers before it, so it runs on every core.
func (ppm *pruningProofManager) hashProofHeaders(headers []externalapi.BlockHeader) []*externalapi.DomainHash {
	blockHashes := make([]*externalapi.DomainHash, len(headers))
	var next atomic.Int64
	var waitGroup sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), len(headers)) {
		waitGroup.Add(1)
		spawn("pruningProofManager.hashProofHeaders", func() {
			defer waitGroup.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(headers) {
					return
				}
				blockHashes[i] = consensushashing.HeaderHash(headers[i])
				headers[i].BlockLevel(ppm.maxBlockLevel)
			}
		})
	}
	waitGroup.Wait()
	return blockHashes
}

func (ppm *pruningProofManager) BuildPruningPointProof(stagingArea *model.StagingArea) (*externalapi.PruningPointProof, error) {
	onEnd := logger.LogAndMeasureExecutionTime(log, "BuildPruningPointProof")
	defer onEnd()

	pruningPoint, err := ppm.pruningStore.PruningPoint(ppm.databaseContext, stagingArea)
	if err != nil {
		return nil, err
	}

	if ppm.cachedPruningPoint != nil && ppm.cachedPruningPoint.Equal(pruningPoint) {
		return ppm.cachedProof, nil
	}

	proof, err := ppm.buildPruningPointProof(stagingArea)
	if err != nil {
		return nil, err
	}

	ppm.cachedProof = proof
	ppm.cachedPruningPoint = pruningPoint

	return proof, nil
}

func (ppm *pruningProofManager) buildPruningPointProof(stagingArea *model.StagingArea) (*externalapi.PruningPointProof, error) {
	onEnd := logger.LogAndMeasureExecutionTime(log, "buildPruningPointProof")
	defer onEnd()

	pruningPoint, err := ppm.pruningStore.PruningPoint(ppm.databaseContext, stagingArea)
	if err != nil {
		return nil, err
	}
	if pruningPoint.Equal(ppm.genesisHash) {
		return &externalapi.PruningPointProof{}, nil
	}

	pruningPointHeader, err := ppm.blockHeaderStore.BlockHeader(ppm.databaseContext, stagingArea, pruningPoint)
	if err != nil {
		return nil, err
	}

	maxLevel := len(ppm.parentsManager.Parents(pruningPointHeader)) - 1
	headersByLevel := make(map[int][]externalapi.BlockHeader)
	selectedTipByLevel := make([]*externalapi.DomainHash, maxLevel+1)

	pruningPointLevel := pruningPointHeader.BlockLevel(ppm.maxBlockLevel)

	// Stage VirtualGenesisBlockHash GHOSTDAG data in all level stores and set up parents
	// This ensures we have a fallback when no parents exist at a certain level
	virtualGenesisGD := externalapi.NewBlockGHOSTDAGData(
		0,
		big.NewInt(0),
		nil,
		nil,
		nil,
		nil,
		externalapi.KType(1),
	)
	for i := 0; i <= maxLevel; i++ {
		ppm.ghostdagDataStores[i].Stage(stagingArea, model.VirtualGenesisBlockHash, virtualGenesisGD, false)
		// Set up VirtualGenesisBlockHash as having no parents in the DAG topology
		if err := ppm.dagTopologyManagers[i].SetParents(stagingArea, model.VirtualGenesisBlockHash, nil); err != nil {
			return nil, err
		}
	}

	for blockLevel := maxLevel; blockLevel >= 0; blockLevel-- {
		var selectedTip *externalapi.DomainHash

		if blockLevel <= pruningPointLevel {
			selectedTip = pruningPoint
		} else {
			blockLevelParents := ppm.parentsManager.ParentsAtLevel(pruningPointHeader, blockLevel)
			selectedTipCandidates := make([]*externalapi.DomainHash, 0, len(blockLevelParents))

			for _, parent := range blockLevelParents {
				_, err := ppm.ghostdagDataStores[blockLevel].Get(ppm.databaseContext, stagingArea, parent, false)
				if database.IsNotFoundError(err) {
					continue
				}
				if err != nil {
					return nil, err
				}
				selectedTipCandidates = append(selectedTipCandidates, parent)
			}

			if len(selectedTipCandidates) == 0 {
				log.Debugf("No known GHOSTDAG parents at level %d for pruning point %s. Falling back to VirtualGenesisBlockHash.",
					blockLevel, pruningPoint)
				selectedTip = model.VirtualGenesisBlockHash
			} else {
				selectedTip, err = ppm.ghostdagManagers[blockLevel].ChooseSelectedParent(stagingArea, selectedTipCandidates...)
				if err != nil {
					return nil, err
				}
			}
		}

		selectedTipByLevel[blockLevel] = selectedTip

		blockAtDepth2M, err := ppm.blockAtDepth(stagingArea, ppm.ghostdagDataStores[blockLevel], selectedTip, ppm.proofRootDepth())
		if err != nil {
			return nil, err
		}

		root := blockAtDepth2M
		var blockAtDepthMAtNextLevel *externalapi.DomainHash
		if blockLevel != maxLevel && !selectedTipByLevel[blockLevel+1].Equal(model.VirtualGenesisBlockHash) {
			blockAtDepthMAtNextLevel, err = ppm.blockAtDepth(stagingArea, ppm.ghostdagDataStores[blockLevel+1],
				selectedTipByLevel[blockLevel+1], ppm.pruningProofM)
			if err != nil {
				return nil, err
			}
			root, err = ppm.linkedProofRoot(stagingArea, blockLevel, blockAtDepth2M, blockAtDepthMAtNextLevel)
			if err != nil {
				return nil, err
			}
		}

		log.Debugf("Level %d root decision: selectedTip=%s blockAtDepth2M=%s blockAtDepthMAtNextLevel=%s root=%s",
			blockLevel, selectedTip, blockAtDepth2M, blockAtDepthMAtNextLevel, root)

		headers, err := ppm.proofLevelHeaders(stagingArea, blockLevel, root, selectedTip, blockAtDepthMAtNextLevel)
		if err != nil {
			return nil, err
		}
		headersByLevel[blockLevel] = headers
	}

	proof := &externalapi.PruningPointProof{Headers: make([][]externalapi.BlockHeader, len(headersByLevel))}
	for i := 0; i < len(headersByLevel); i++ {
		proof.Headers[i] = headersByLevel[i]
	}

	return proof, nil
}

// linkedProofRoot returns the block a proof level starts at: the block at depth 2m, or a deeper one, so that the
// level holds the block at depth m of the level above it.
//
// That link is what lets a node compare the proof with its own DAG. A level alone covers only the last 2m blocks
// of its kind, minutes of the chain at level 0, and shares nothing with the DAG of a node that was offline for
// longer. With every level reaching into the one above, up to the levels that start at genesis, the proof meets
// that DAG on some level that is long enough to compare.
func (ppm *pruningProofManager) linkedProofRoot(stagingArea *model.StagingArea, blockLevel int,
	blockAtDepth2M, blockAtDepthMAtNextLevel *externalapi.DomainHash,
) (*externalapi.DomainHash, error) {
	dagTopologyManager := ppm.dagTopologyManagers[blockLevel]
	isLinked, err := dagTopologyManager.IsAncestorOf(stagingArea, blockAtDepth2M, blockAtDepthMAtNextLevel)
	if err != nil {
		return nil, err
	}
	if isLinked {
		return blockAtDepth2M, nil
	}

	// Walk down from the block of the level above to the first chain block that has both in its future.
	current := blockAtDepthMAtNextLevel
	for {
		isAncestor, err := dagTopologyManager.IsAncestorOf(stagingArea, current, blockAtDepth2M)
		if err != nil {
			return nil, err
		}
		if isAncestor {
			return current, nil
		}

		ghostdagData, err := ppm.ghostdagDataStores[blockLevel].Get(ppm.databaseContext, stagingArea, current, false)
		if err != nil {
			return nil, err
		}
		current = ghostdagData.SelectedParent()
		if current == nil || current.Equal(model.VirtualGenesisBlockHash) {
			return nil, errors.Errorf("no common ancestor between %s and %s at level %d",
				blockAtDepth2M, blockAtDepthMAtNextLevel, blockLevel)
		}
	}
}

// proofLevelHeaders returns the headers of a proof level: the blocks from root up to selectedTip, and up to
// blockAtDepthMAtNextLevel when it is not nil. Parents come before their children, as the validator needs them;
// blue work alone does not order them that way (see ghostdagManager.Less).
func (ppm *pruningProofManager) proofLevelHeaders(stagingArea *model.StagingArea, blockLevel int,
	root, selectedTip, blockAtDepthMAtNextLevel *externalapi.DomainHash,
) ([]externalapi.BlockHeader, error) {
	// The virtual genesis is not a block: nothing is known at this level.
	if root.Equal(model.VirtualGenesisBlockHash) {
		return []externalapi.BlockHeader{}, nil
	}

	dagTopologyManager := ppm.dagTopologyManagers[blockLevel]
	isInProof := func(blockHash *externalapi.DomainHash) (bool, error) {
		isInProof, err := dagTopologyManager.IsAncestorOf(stagingArea, blockHash, selectedTip)
		if err != nil || isInProof || blockAtDepthMAtNextLevel == nil {
			return isInProof, err
		}
		return dagTopologyManager.IsAncestorOf(stagingArea, blockHash, blockAtDepthMAtNextLevel)
	}

	childrenInProof := map[externalapi.DomainHash][]*externalapi.DomainHash{*root: nil}
	pendingParents := make(map[externalapi.DomainHash]int)
	stack := []*externalapi.DomainHash{root}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		children, err := dagTopologyManager.Children(stagingArea, current)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			if child.Equal(model.VirtualBlockHash) {
				continue
			}
			if _, ok := childrenInProof[*child]; !ok {
				isChildInProof, err := isInProof(child)
				if err != nil {
					return nil, err
				}
				if !isChildInProof {
					continue
				}
				childrenInProof[*child] = nil
				stack = append(stack, child)
			}
			childrenInProof[*current] = append(childrenInProof[*current], child)
			pendingParents[*child]++
		}
	}

	headers := make([]externalapi.BlockHeader, 0, len(childrenInProof))
	ready := ppm.dagTraversalManagers[blockLevel].NewUpHeap(stagingArea)
	if err := ready.Push(root); err != nil {
		return nil, err
	}
	for ready.Len() > 0 {
		current := ready.Pop()
		header, err := ppm.blockHeaderStore.BlockHeader(ppm.databaseContext, stagingArea, current)
		if err != nil {
			return nil, err
		}
		headers = append(headers, header)
		for _, child := range childrenInProof[*current] {
			pendingParents[*child]--
			if pendingParents[*child] > 0 {
				continue
			}
			if err := ready.Push(child); err != nil {
				return nil, err
			}
		}
	}
	return headers, nil
}

func (ppm *pruningProofManager) blockAtDepth(stagingArea *model.StagingArea, ghostdagDataStore model.GHOSTDAGDataStore, highHash *externalapi.DomainHash, depth uint64) (*externalapi.DomainHash, error) {
	currentBlockHash := highHash
	highBlockGHOSTDAGData, err := ghostdagDataStore.Get(ppm.databaseContext, stagingArea, highHash, false)
	if database.IsNotFoundError(err) {
		log.Infof("isPruningPointInPruningDepth failed to retrieve with %s\n", highHash)
		return nil, err
	}
	if err != nil {
		return nil, err
	}

	requiredBlueScore := uint64(0)
	if highBlockGHOSTDAGData.BlueScore() > depth {
		requiredBlueScore = highBlockGHOSTDAGData.BlueScore() - depth
	}

	currentBlockGHOSTDAGData := highBlockGHOSTDAGData
	// If we used `BlockIterator` we'd need to do more calls to `ghostdagDataStore` so we can get the blueScore
	for currentBlockGHOSTDAGData.BlueScore() >= requiredBlueScore {
		selectedParent := currentBlockGHOSTDAGData.SelectedParent()
		if selectedParent == nil || selectedParent.Equal(model.VirtualGenesisBlockHash) {
			break
		}

		currentBlockHash = selectedParent
		currentBlockGHOSTDAGData, err = ghostdagDataStore.Get(ppm.databaseContext, stagingArea, currentBlockHash, false)
		if err != nil {
			return nil, err
		}
	}
	return currentBlockHash, nil
}

func (ppm *pruningProofManager) ValidatePruningPointProof(pruningPointProof *externalapi.PruningPointProof) error {
	onEnd := logger.LogAndMeasureExecutionTime(log, "ValidatePruningPointProof")
	defer onEnd()

	stagingArea := model.NewStagingArea()

	if len(pruningPointProof.Headers) == 0 {
		return errors.Wrap(ruleerrors.ErrPruningProofEmpty, "pruning proof is empty")
	}

	level0Headers := pruningPointProof.Headers[0]
	// The pruning point is the last level-0 header, so level 0 must hold at least one. The proof comes
	// straight from an IBD peer and nothing before this checks it; indexing an empty level panicked,
	// which took the node down instead of rejecting the proof.
	if len(level0Headers) == 0 {
		return errors.Wrap(ruleerrors.ErrPruningProofEmpty, "pruning proof has no level 0 headers")
	}
	pruningPointHeader := level0Headers[len(level0Headers)-1]
	// pruningPoint := consensushashing.HeaderHash(pruningPointHeader)
	pruningPointBlockLevel := pruningPointHeader.BlockLevel(ppm.maxBlockLevel)
	maxLevel := len(ppm.parentsManager.Parents(pruningPointHeader)) - 1
	if maxLevel >= len(pruningPointProof.Headers) {
		return errors.Wrapf(ruleerrors.ErrPruningProofEmpty, "proof has only %d levels while pruning point "+
			"has parents from %d levels", len(pruningPointProof.Headers), maxLevel+1)
	}

	blockHeaderStore, blockRelationStores, reachabilityDataStores, ghostdagDataStores, err := ppm.dagStores(maxLevel)
	if err != nil {
		return err
	}

	reachabilityManagers, dagTopologyManagers, ghostdagManagers, _ := ppm.dagProcesses(maxLevel, blockHeaderStore, blockRelationStores, reachabilityDataStores, ghostdagDataStores)

	defer func() {
		for i := 0; i <= maxLevel; i++ {
			ghostdagDataStores[i].UnstageAll(stagingArea)
			blockRelationStores[i].UnstageAll(stagingArea)
			reachabilityDataStores[i].UnstageAll(stagingArea)
		}
		blockHeaderStore.UnstageAll(stagingArea)
		stagingArea = nil
	}()

	for blockLevel := 0; blockLevel <= maxLevel; blockLevel++ {
		err := reachabilityManagers[blockLevel].Init(stagingArea)
		if err != nil {
			return err
		}

		err = dagTopologyManagers[blockLevel].SetParents(stagingArea, model.VirtualGenesisBlockHash, nil)
		if err != nil {
			return err
		}

		gd := externalapi.NewBlockGHOSTDAGData(
			0,
			big.NewInt(0),
			nil,
			nil,
			nil,
			nil,
			externalapi.KType(1),
		)
		// Set a sensible default dynamic K for virtual genesis
		ghostdagDataStores[blockLevel].Stage(stagingArea, model.VirtualGenesisBlockHash, gd, false)
	}

	selectedTipByLevel := make([]*externalapi.DomainHash, maxLevel+1)
	for blockLevel := maxLevel; blockLevel >= 0; blockLevel-- {
		levelStartTime := time.Now()
		headers := make([]externalapi.BlockHeader, len(pruningPointProof.Headers[blockLevel]))
		copy(headers, pruningPointProof.Headers[blockLevel])
		totalHeaders := len(headers)
		log.Infof("Validating level %d from the pruning point proof (%d headers)", blockLevel, totalHeaders)
		lastProgressLogTime := time.Now()

		var (
			parentsLookupDuration          time.Duration
			setParentsDuration             time.Duration
			ghostdagDuration               time.Duration
			chooseSelectedParentDuration   time.Duration
			reachabilityAddDuration        time.Duration
			reachabilityUpdateRootDuration time.Duration
			parentsLookupCount             int
			reindexRootUpdateCount         int
		)

		var selectedTip *externalapi.DomainHash
		var blockHashes []*externalapi.DomainHash
		for i, header := range headers {
			if i%proofHeaderHashBatchSize == 0 {
				blockHashes = ppm.hashProofHeaders(headers[i:min(i+proofHeaderHashBatchSize, len(headers))])
			}
			blockHash := blockHashes[i%proofHeaderHashBatchSize]
			// BlockLevel gives a parentless header the maximal level without computing its proof of
			// work, because only genesis is parentless. Any other parentless header would pass the
			// level check below at every level for free.
			if len(header.DirectParents()) == 0 && !blockHash.Equal(ppm.genesisHash) {
				return errors.Wrapf(ruleerrors.ErrPruningProofParentlessHeader, "the proof header %s at "+
					"level %d has no parents and is not genesis", blockHash, blockLevel)
			}
			if header.BlockLevel(ppm.maxBlockLevel) < blockLevel {
				return errors.Wrapf(ruleerrors.ErrPruningProofWrongBlockLevel, "block %s level is %d when it's "+
					"expected to be at least %d", blockHash, header.BlockLevel(ppm.maxBlockLevel), blockLevel)
			}
			if err := ppm.checkProofHeaderProofOfWork(blockHash, header); err != nil {
				return err
			}

			blockHeaderStore.Stage(stagingArea, blockHash, header)

			var parents []*externalapi.DomainHash
			parentsLookupStart := time.Now()
			for _, parent := range ppm.parentsManager.ParentsAtLevel(header, blockLevel) {
				parentsLookupCount++
				_, err := ghostdagDataStores[blockLevel].Get(ppm.databaseContext, stagingArea, parent, false)
				if database.IsNotFoundError(err) {
					continue
				}
				if err != nil {
					return err
				}

				parents = append(parents, parent)
			}

			if len(parents) == 0 {
				if i != 0 {
					return errors.Wrapf(ruleerrors.ErrPruningProofHeaderWithNoKnownParents, "the proof header "+
						"%s is missing known parents", blockHash)
				}
				parents = append(parents, model.VirtualGenesisBlockHash)
			}

			parentsLookupDuration += time.Since(parentsLookupStart)

			setParentsStart := time.Now()
			err := dagTopologyManagers[blockLevel].SetParents(stagingArea, blockHash, parents)
			if err != nil {
				return err
			}
			setParentsDuration += time.Since(setParentsStart)

			ghostdagStart := time.Now()
			err = ghostdagManagers[blockLevel].GHOSTDAG(stagingArea, blockHash)
			if err != nil {
				return err
			}
			ghostdagDuration += time.Since(ghostdagStart)

			reachabilityAddStart := time.Now()
			err = reachabilityManagers[blockLevel].AddBlock(stagingArea, blockHash)
			if err != nil {
				return err
			}
			reachabilityAddDuration += time.Since(reachabilityAddStart)

			// After AddBlock: DAGKnight reads blockHash's reachability.
			chooseSelectedParentStart := time.Now()
			if selectedTip == nil {
				selectedTip = blockHash
			} else {
				selectedTip, err = ghostdagManagers[blockLevel].ChooseSelectedParent(stagingArea, selectedTip, blockHash)
				if err != nil {
					return err
				}
			}
			chooseSelectedParentDuration += time.Since(chooseSelectedParentStart)

			if selectedTip.Equal(blockHash) && ((i+1)%pruningProofReindexRootUpdateInterval == 0 || i+1 == len(headers)) {
				reindexRootUpdateCount++
				reachabilityUpdateRootStart := time.Now()
				err := reachabilityManagers[blockLevel].UpdateReindexRoot(stagingArea, selectedTip)
				if err != nil {
					return err
				}
				reachabilityUpdateRootDuration += time.Since(reachabilityUpdateRootStart)
			}

			if totalHeaders > 0 && time.Since(lastProgressLogTime) >= pruningProofProgressLogInterval {
				processed := i + 1
				elapsed := time.Since(levelStartTime)
				rate := float64(processed) / elapsed.Seconds()
				eta := time.Duration(0)
				if rate > 0 {
					eta = time.Duration(float64(totalHeaders-processed)/rate) * time.Second
				}

				perHdr := func(d time.Duration) float64 {
					if processed == 0 {
						return 0
					}
					return float64(d.Microseconds()) / float64(processed)
				}

				timingSummary := fmt.Sprintf(
					"cost_us/hdr parents=%.1f setParents=%.1f ghostdag=%.1f chooseSP=%.1f reachAdd=%.1f reindexRoot=%.1f parentsLookups=%d rootUpdates=%d",
					perHdr(parentsLookupDuration),
					perHdr(setParentsDuration),
					perHdr(ghostdagDuration),
					perHdr(chooseSelectedParentDuration),
					perHdr(reachabilityAddDuration),
					perHdr(reachabilityUpdateRootDuration),
					parentsLookupCount,
					reindexRootUpdateCount,
				)
				log.Infof("Pruning proof validate level %d progress: %d/%d (%.1f%%) elapsed=%s rate=%.0f hdr/s eta~%s",
					blockLevel, processed, totalHeaders, 100*float64(processed)/float64(totalHeaders), elapsed.Truncate(time.Second), rate, eta.Truncate(time.Second))
				log.Debugf("Pruning proof validate level %d timings: %s", blockLevel, timingSummary)
				lastProgressLogTime = time.Now()
			}
		}

		// If no headers were processed (totalHeaders == 0), selectedTip will be nil.
		// In this case, we need to set a default selected tip.
		if selectedTip == nil {
			if blockLevel <= pruningPointBlockLevel {
				// For levels at or below pruning point level, use the pruning point itself
				selectedTip = consensushashing.HeaderHash(pruningPointHeader)
			} else {
				// For levels above pruning point level, use VirtualGenesisBlockHash as a sentinel
				// This indicates that there are no blocks at this level in the proof
				selectedTip = model.VirtualGenesisBlockHash
			}
		}

		// Set selectedTipByLevel before we need to access it for the next level
		selectedTipByLevel[blockLevel] = selectedTip

		log.Debugf("Finished validating level %d from the pruning point proof (headers=%d selectedTip=%s duration=%s)",
			blockLevel, totalHeaders, selectedTip, time.Since(levelStartTime).Truncate(time.Second))

		if blockLevel < maxLevel {
			// Skip blockAtDepth validation if the next level's selected tip is VirtualGenesisBlockHash
			// (meaning no blocks exist at that level in the proof)
			if selectedTipByLevel[blockLevel+1] != nil && !selectedTipByLevel[blockLevel+1].Equal(model.VirtualGenesisBlockHash) {
				blockAtDepthMAtNextLevel, err := ppm.blockAtDepth(stagingArea, ghostdagDataStores[blockLevel+1], selectedTipByLevel[blockLevel+1], ppm.pruningProofM)
				if err != nil {
					return err
				}

				hasBlockAtDepthMAtNextLevel, err := blockRelationStores[blockLevel].Has(ppm.databaseContext, stagingArea, blockAtDepthMAtNextLevel)
				if err != nil {
					return err
				}

				if !hasBlockAtDepthMAtNextLevel {
					return errors.Wrapf(ruleerrors.ErrPruningProofMissingBlockAtDepthMFromNextLevel, "proof level %d "+
						"is missing the block at depth m in level %d", blockLevel, blockLevel+1)
				}
			}
		}

		// For levels above pruning point level, the selected tip must be a parent of the pruning point
		// or VirtualGenesisBlockHash (if no blocks exist at this level)
		if blockLevel > pruningPointBlockLevel {
			if !selectedTip.Equal(model.VirtualGenesisBlockHash) && !ppm.parentsManager.ParentsAtLevel(pruningPointHeader, blockLevel).Contains(selectedTip) {
				return errors.Wrapf(ruleerrors.ErrPruningProofMissesBlocksBelowPruningPoint, "the selected tip %s at "+
					"level %d is not a parent of the pruning point", selectedTip, blockLevel)
			}
		}
	}

	currentDAGPruningPoint, err := ppm.pruningStore.PruningPoint(ppm.databaseContext, model.NewStagingArea())
	if err != nil {
		return err
	}

	currentDAGPruningPointHeader, err := ppm.blockHeaderStore.BlockHeader(ppm.databaseContext, model.NewStagingArea(), currentDAGPruningPoint)
	if err != nil {
		return err
	}

	for blockLevel, selectedTip := range selectedTipByLevel {
		if blockLevel <= pruningPointBlockLevel {
			if !selectedTip.Equal(consensushashing.HeaderHash(pruningPointHeader)) {
				return errors.Wrapf(ruleerrors.ErrPruningProofSelectedTipIsNotThePruningPoint, "the pruning "+
					"proof selected tip %s at level %d is not the pruning point", selectedTip, blockLevel)
			}
		} else {
			// For levels above pruning point level, the selected tip must be a parent of the pruning point
			// at that level, or VirtualGenesisBlockHash (if no blocks exist at this level)
			if !selectedTip.Equal(model.VirtualGenesisBlockHash) && !ppm.parentsManager.ParentsAtLevel(pruningPointHeader, blockLevel).Contains(selectedTip) {
				return errors.Wrapf(ruleerrors.ErrPruningProofSelectedTipNotParentOfPruningPoint, "the pruning "+
					"proof selected tip %s at level %d is not a parent of the of the pruning point on the same "+
					"level", selectedTip, blockLevel)
			}
		}

		// Skip further validation if selected tip is VirtualGenesisBlockHash (no blocks at this level)
		if selectedTip.Equal(model.VirtualGenesisBlockHash) {
			continue
		}

		selectedTipGHOSTDAGData, err := ghostdagDataStores[blockLevel].Get(ppm.databaseContext, stagingArea, selectedTip, false)
		if err != nil {
			return err
		}

		if selectedTipGHOSTDAGData.BlueScore() < 2*ppm.pruningProofM {
			continue
		}

		current := selectedTip
		currentGHOSTDAGData := selectedTipGHOSTDAGData
		var commonAncestor *externalapi.DomainHash
		var commonAncestorGHOSTDAGData *externalapi.BlockGHOSTDAGData
		var currentDAGCommonAncestorGHOSTDAGData *externalapi.BlockGHOSTDAGData
		for {
			currentDAGHOSTDAGData, err := ppm.ghostdagDataStores[blockLevel].Get(ppm.databaseContext, model.NewStagingArea(), current, false)
			if err == nil {
				commonAncestor = current
				commonAncestorGHOSTDAGData = currentGHOSTDAGData
				currentDAGCommonAncestorGHOSTDAGData = currentDAGHOSTDAGData
				break
			}

			if !database.IsNotFoundError(err) {
				return err
			}

			current = currentGHOSTDAGData.SelectedParent()
			if current == nil || current.Equal(model.VirtualGenesisBlockHash) {
				break
			}

			currentGHOSTDAGData, err = ghostdagDataStores[blockLevel].Get(ppm.databaseContext, stagingArea, current, false)
			if err != nil {
				return err
			}
		}

		if commonAncestor != nil {
			selectedTipBlueWorkDiff := big.NewInt(0).Sub(selectedTipGHOSTDAGData.BlueWork(), commonAncestorGHOSTDAGData.BlueWork())
			currentDAGPruningPointParents := ppm.parentsManager.ParentsAtLevel(currentDAGPruningPointHeader, blockLevel)

			foundBetterParent := false
			for _, parent := range currentDAGPruningPointParents {
				parentGHOSTDAGData, err := ppm.ghostdagDataStores[blockLevel].Get(ppm.databaseContext, model.NewStagingArea(), parent, false)
				if err != nil {
					return err
				}

				parentBlueWorkDiff := big.NewInt(0).Sub(parentGHOSTDAGData.BlueWork(), currentDAGCommonAncestorGHOSTDAGData.BlueWork())
				if parentBlueWorkDiff.Cmp(selectedTipBlueWorkDiff) >= 0 {
					foundBetterParent = true
					break
				}
			}

			if foundBetterParent {
				return errors.Wrapf(ruleerrors.ErrPruningProofInsufficientBlueWork, "the proof doesn't "+
					"have sufficient blue work in order to replace the current DAG")
			}
			return nil
		}
	}

	// The proof shares no blocks with the current DAG. It is better only on a level where it has 2m
	// blue blocks and the current DAG does not, as in rusty-kaspa. Without the proof-side check this
	// loop looked at the current DAG alone, and its first level (maxLevel, where the current pruning
	// point is normally absent) accepted any proof, including one with no proof of work at all.
	for blockLevel := maxLevel; blockLevel >= 0; blockLevel-- {
		proofSelectedTip := selectedTipByLevel[blockLevel]
		if proofSelectedTip.Equal(model.VirtualGenesisBlockHash) {
			continue
		}
		proofSelectedTipGHOSTDAGData, err := ghostdagDataStores[blockLevel].Get(
			ppm.databaseContext, stagingArea, proofSelectedTip, false)
		if err != nil {
			return err
		}
		if proofSelectedTipGHOSTDAGData.BlueScore() < 2*ppm.pruningProofM {
			continue
		}

		currentDAGPruningPointParents, err := ppm.dagTopologyManagers[blockLevel].Parents(model.NewStagingArea(), currentDAGPruningPoint)
		// If the current pruning point doesn't have a parent at this level, we consider the proof state to be better.
		if database.IsNotFoundError(err) {
			return nil
		}
		if err != nil {
			return err
		}

		for _, parent := range currentDAGPruningPointParents {
			parentGHOSTDAGData, err := ppm.ghostdagDataStores[blockLevel].Get(ppm.databaseContext, model.NewStagingArea(), parent, false)
			if err != nil {
				return err
			}

			if parentGHOSTDAGData.BlueScore() < 2*ppm.pruningProofM {
				return nil
			}
		}
	}

	return errors.Wrapf(ruleerrors.ErrPruningProofInsufficientBlueWork, "the pruning proof doesn't have any "+
		"shared blocks with the known DAGs, but doesn't have enough headers from levels higher than the existing block levels.")
}

func (ppm *pruningProofManager) dagStores(maxLevel int) (model.BlockHeaderStore, []model.BlockRelationStore, []model.ReachabilityDataStore, []model.GHOSTDAGDataStore, error) {
	blockRelationStores := make([]model.BlockRelationStore, maxLevel+1)
	reachabilityDataStores := make([]model.ReachabilityDataStore, maxLevel+1)
	ghostdagDataStores := make([]model.GHOSTDAGDataStore, maxLevel+1)

	prefix := consensusDB.MakeBucket([]byte("pruningProofManager"))
	blockHeaderStore, err := blockheaderstore.New(ppm.databaseContext, prefix, 0, false)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	for i := 0; i <= maxLevel; i++ {
		blockRelationStores[i] = blockrelationstore.New(prefix, 0, false)
		reachabilityDataStores[i] = reachabilitydatastore.New(prefix, 0, false)
		ghostdagDataStores[i] = ghostdagdatastore.New(prefix, 0, false)
	}

	return blockHeaderStore, blockRelationStores, reachabilityDataStores, ghostdagDataStores, nil
}

func (ppm *pruningProofManager) dagProcesses(
	maxLevel int,
	blockHeaderStore model.BlockHeaderStore,
	blockRelationStores []model.BlockRelationStore,
	reachabilityDataStores []model.ReachabilityDataStore,
	ghostdagDataStores []model.GHOSTDAGDataStore) (
	[]model.ReachabilityManager,
	[]model.DAGTopologyManager,
	[]model.GHOSTDAGManager,
	[]model.DAGTraversalManager,
) {
	reachabilityManagers := make([]model.ReachabilityManager, ppm.maxBlockLevel+1)
	dagTopologyManagers := make([]model.DAGTopologyManager, ppm.maxBlockLevel+1)
	ghostdagManagers := make([]model.GHOSTDAGManager, ppm.maxBlockLevel+1)
	dagTraversalManagers := make([]model.DAGTraversalManager, ppm.maxBlockLevel+1)

	for i := 0; i <= maxLevel; i++ {
		reachabilityManagers[i] = reachabilitymanager.New(
			ppm.databaseContext,
			ghostdagDataStores[i],
			reachabilityDataStores[i])

		dagTopologyManagers[i] = dagtopologymanager.New(
			ppm.databaseContext,
			reachabilityManagers[i],
			blockRelationStores[i],
			ghostdagDataStores[i])

		ghostdagManagers[i] = ghostdagmanager.New(
			ppm.databaseContext,
			dagTopologyManagers[i],
			nil,
			ghostdagDataStores[i],
			blockHeaderStore,
			nil,
			ppm.k,
			ppm.genesisHash)

		dagTraversalManagers[i] = dagtraversalmanager.New(
			ppm.databaseContext,
			dagTopologyManagers[i],
			ghostdagDataStores[i],
			nil,
			reachabilityManagers[i],
			ghostdagManagers[i],
			nil,
			nil,
			nil,
			0)
		ghostdagManagers[i].SetDAGTraversalManager(dagTraversalManagers[i])
	}

	return reachabilityManagers, dagTopologyManagers, ghostdagManagers, dagTraversalManagers
}

func (ppm *pruningProofManager) populateProofReachabilityAndHeaders(pruningPointProof *externalapi.PruningPointProof,
	targetReachabilityDataStore model.ReachabilityDataStore,
) error {
	// We build a DAG of all multi-level relations between blocks in the proof. We make a upHeap of all blocks, so we can iterate
	// over them in a topological way, and then build a DAG where we use all multi-level parents of a block to create edges, except
	// parents that are already in the past of another parent (This can happen between two levels). We run GHOSTDAG on each block of
	// that DAG, because GHOSTDAG is a requirement to calculate reachability. We then dismiss the GHOSTDAG data because it's not related
	// to the GHOSTDAG data of the real DAG, and was used only for reachability.

	// We need two staging areas: stagingArea which is used to commit the reachability data, and tmpStagingArea for the GHOSTDAG data
	// of allProofBlocksUpHeap. The reason we need two areas is that we use the real GHOSTDAG data in order to order the heap in a topological
	// way, and fake GHOSTDAG data for calculating reachability.
	stagingArea := model.NewStagingArea()
	tmpStagingArea := model.NewStagingArea()

	err := targetReachabilityDataStore.Delete(ppm.databaseContext)
	if err != nil && !consensusDB.IsNotFoundError(err) {
		return err
	}

	bucket := consensusDB.MakeBucket([]byte("TMP"))
	ghostdagDataStoreForTargetReachabilityManager := ghostdagdatastore.New(bucket, 0, false)
	gd0 := externalapi.NewBlockGHOSTDAGData(
		0,
		big.NewInt(0),
		nil,
		nil,
		nil,
		nil,
		externalapi.KType(1),
	)
	ghostdagDataStoreForTargetReachabilityManager.Stage(stagingArea, model.VirtualGenesisBlockHash, gd0, false)
	targetReachabilityManager := reachabilitymanager.New(ppm.databaseContext, ghostdagDataStoreForTargetReachabilityManager, targetReachabilityDataStore)
	err = targetReachabilityManager.Init(stagingArea)
	if err != nil {
		return err
	}
	blockRelationStoreForTargetReachabilityManager := blockrelationstore.New(bucket, 0, false)
	dagTopologyManagerForTargetReachabilityManager := dagtopologymanager.New(ppm.databaseContext, targetReachabilityManager, blockRelationStoreForTargetReachabilityManager, nil)
	ghostdagManagerForTargetReachabilityManager := ghostdagmanager.New(ppm.databaseContext, dagTopologyManagerForTargetReachabilityManager, nil, ghostdagDataStoreForTargetReachabilityManager, ppm.blockHeaderStore, nil, ppm.k, nil)
	dagTraversalManagerForTargetReachabilityManager := dagtraversalmanager.New(ppm.databaseContext, dagTopologyManagerForTargetReachabilityManager, ghostdagDataStoreForTargetReachabilityManager, nil, targetReachabilityManager, ghostdagManagerForTargetReachabilityManager, nil, nil, nil, 0)
	ghostdagManagerForTargetReachabilityManager.SetDAGTraversalManager(dagTraversalManagerForTargetReachabilityManager)
	err = dagTopologyManagerForTargetReachabilityManager.SetParents(stagingArea, model.VirtualGenesisBlockHash, nil)
	if err != nil {
		return err
	}

	dagTopologyManager := dagtopologymanager.New(ppm.databaseContext, targetReachabilityManager, nil, nil)
	ghostdagDataStore := ghostdagdatastore.New(bucket, 0, false)
	// Stage VirtualGenesisBlockHash in the temporary store as well for reachability validation
	ghostdagDataStore.Stage(tmpStagingArea, model.VirtualGenesisBlockHash, gd0, false)
	tmpGHOSTDAGManager := ghostdagmanager.New(ppm.databaseContext, nil, nil, ghostdagDataStore, nil, nil, 0, nil)
	dagTraversalManager := dagtraversalmanager.New(ppm.databaseContext, nil, ghostdagDataStore, nil, nil, tmpGHOSTDAGManager, nil, nil, nil, 0)
	type proofBlock struct {
		header         externalapi.BlockHeader
		proofParents   []*externalapi.DomainHash
		children       []*externalapi.DomainHash
		pendingParents int
	}
	dag := make(map[externalapi.DomainHash]proofBlock)
	hashPtrByValue := make(map[externalapi.DomainHash]*externalapi.DomainHash)
	totalHeaders := 0
	for _, headers := range pruningPointProof.Headers {
		totalHeaders += len(headers)
	}
	collectStartTime := time.Now()
	lastCollectProgressLogTime := time.Now()
	processedHeaders := 0
	uniqueBlocks := 0
	if totalHeaders > 0 {
		log.Infof("Pruning proof reachability: collecting proof blocks from %d headers", totalHeaders)
	}
	for _, headers := range pruningPointProof.Headers {
		for _, header := range headers {
			processedHeaders++
			if totalHeaders > 0 && time.Since(lastCollectProgressLogTime) >= pruningProofProgressLogInterval {
				elapsed := time.Since(collectStartTime)
				rate := float64(processedHeaders) / elapsed.Seconds()
				eta := time.Duration(0)
				if rate > 0 {
					eta = time.Duration(float64(totalHeaders-processedHeaders)/rate) * time.Second
				}
				log.Infof("Pruning proof reachability: collecting proof blocks progress: %d/%d (%.1f%%) elapsed=%s rate=%.0f hdr/s eta~%s unique=%d",
					processedHeaders, totalHeaders, 100*float64(processedHeaders)/float64(totalHeaders), elapsed.Truncate(time.Second), rate, eta.Truncate(time.Second), uniqueBlocks)
				lastCollectProgressLogTime = time.Now()
			}

			blockHash := consensushashing.HeaderHash(header)
			if _, ok := dag[*blockHash]; ok {
				continue
			}
			uniqueBlocks++

			hashPtrByValue[*blockHash] = blockHash
			dag[*blockHash] = proofBlock{header: header}

			// We stage temporary GHOSTDAG data that is needed in order to sort allProofBlocksUpHeap.
			ghostdagDataStore.Stage(tmpStagingArea, blockHash, externalapi.NewBlockGHOSTDAGData(header.BlueScore(), header.BlueWork(), nil, nil, nil, nil, externalapi.KType(1)), false)
		}
	}
	log.Infof("Pruning proof reachability: building temporary DAG for %d unique proof blocks", len(dag))

	readyProofBlocksUpHeap := dagTraversalManager.NewUpHeap(tmpStagingArea)
	for hash, block := range dag {
		proofParentsSet := make(map[externalapi.DomainHash]struct{})
		proofParents := make([]*externalapi.DomainHash, 0)
		for level := 0; level <= ppm.maxBlockLevel; level++ {
			for _, parent := range ppm.parentsManager.ParentsAtLevel(block.header, level) {
				parentHash, ok := hashPtrByValue[*parent]
				if !ok {
					continue
				}
				if _, exists := proofParentsSet[*parentHash]; exists {
					continue
				}
				proofParentsSet[*parentHash] = struct{}{}
				proofParents = append(proofParents, parentHash)
			}
		}
		block.proofParents = proofParents
		block.pendingParents = len(proofParents)
		dag[hash] = block
	}

	for hash, block := range dag {
		for _, parent := range block.proofParents {
			parentBlock := dag[*parent]
			parentBlock.children = append(parentBlock.children, hashPtrByValue[hash])
			dag[*parent] = parentBlock
		}
		if block.pendingParents == 0 {
			err = readyProofBlocksUpHeap.Push(hashPtrByValue[hash])
			if err != nil {
				return err
			}
		}
	}

	startTime := time.Now()
	lastProgressLogTime := time.Now()
	processed := 0
	totalBlocks := len(dag)
	for readyProofBlocksUpHeap.Len() > 0 {
		blockHash := readyProofBlocksUpHeap.Pop()
		processed++
		block := dag[*blockHash]
		parentsHeap := dagTraversalManager.NewDownHeap(tmpStagingArea)
		for _, parentHash := range block.proofParents {
			err = parentsHeap.Push(parentHash)
			if err != nil {
				return err
			}
		}

		fakeParents := []*externalapi.DomainHash{}
		for parentsHeap.Len() > 0 {
			parent := parentsHeap.Pop()
			isAncestorOfAny, err := dagTopologyManager.IsAncestorOfAny(stagingArea, parent, fakeParents)
			if err != nil {
				return err
			}

			if isAncestorOfAny {
				continue
			}

			fakeParents = append(fakeParents, parent)
		}

		if len(fakeParents) == 0 {
			fakeParents = append(fakeParents, model.VirtualGenesisBlockHash)
		}

		err := dagTopologyManagerForTargetReachabilityManager.SetParents(stagingArea, blockHash, fakeParents)
		if err != nil {
			return err
		}

		err = ghostdagManagerForTargetReachabilityManager.GHOSTDAG(stagingArea, blockHash)
		if err != nil {
			return err
		}

		err = targetReachabilityManager.AddBlock(stagingArea, blockHash)
		if err != nil {
			return err
		}

		for _, childHash := range block.children {
			childBlock := dag[*childHash]
			childBlock.pendingParents--
			if childBlock.pendingParents < 0 {
				return errors.Errorf("proof reachability child %s was released more than once", childHash)
			}
			dag[*childHash] = childBlock
			if childBlock.pendingParents == 0 {
				err = readyProofBlocksUpHeap.Push(childHash)
				if err != nil {
					return err
				}
			}
		}

		if totalBlocks > 0 && time.Since(lastProgressLogTime) >= pruningProofProgressLogInterval {
			elapsed := time.Since(startTime)
			rate := float64(processed) / elapsed.Seconds()
			eta := time.Duration(0)
			if rate > 0 {
				eta = time.Duration(float64(totalBlocks-processed)/rate) * time.Second
			}
			log.Infof("Pruning proof reachability progress: %d/%d (%.1f%%) elapsed=%s rate=%.0f blk/s eta~%s",
				processed, totalBlocks, 100*float64(processed)/float64(totalBlocks), elapsed.Truncate(time.Second), rate, eta.Truncate(time.Second))
			lastProgressLogTime = time.Now()
		}
	}
	if processed != totalBlocks {
		return errors.Errorf("pruning proof reachability could only process %d/%d blocks; some proof blocks were left without all parents available", processed, totalBlocks)
	}
	log.Infof("Pruning proof reachability: finished (blocks=%d duration=%s)", processed, time.Since(startTime).Truncate(time.Second))

	commitStartTime := time.Now()
	log.Infof("Pruning proof reachability: committing reachability data")
	err = staging.CommitAllChanges(ppm.databaseContext, stagingArea)
	if err != nil {
		return err
	}
	log.Infof("Pruning proof reachability: committed reachability data (duration=%s)", time.Since(commitStartTime).Truncate(time.Second))

	ghostdagDataStoreForTargetReachabilityManager.UnstageAll(stagingArea)
	blockRelationStoreForTargetReachabilityManager.UnstageAll(stagingArea)
	ghostdagDataStore.UnstageAll(tmpStagingArea)

	// Clear references to aid GC in low-memory or no-GC environments

	return nil
}

// ApplyPruningPointProof applies the given pruning proof to the current consensus. Specifically,
// it's meant to be used against the StagingConsensus during headers-proof IBD. Note that for
// performance reasons this operation is NOT atomic. If the process fails for whatever reason
// (e.g. the process was killed) then the database for this consensus MUST be discarded.
func (ppm *pruningProofManager) ApplyPruningPointProof(pruningPointProof *externalapi.PruningPointProof) error {
	onEnd := logger.LogAndMeasureExecutionTime(log, "ApplyPruningPointProof")
	defer onEnd()

	stagingArea := model.NewStagingArea()
	stageStartTime := time.Now()
	totalHeaders := 0
	for _, headers := range pruningPointProof.Headers {
		totalHeaders += len(headers)
	}
	log.Infof("Applying pruning point proof: staging %d headers", totalHeaders)
	staged := 0
	lastProgressLogTime := time.Now()
	for _, headers := range pruningPointProof.Headers {
		for _, header := range headers {
			blockHash := consensushashing.HeaderHash(header)
			ppm.blockHeaderStore.Stage(stagingArea, blockHash, header)
			staged++

			if totalHeaders > 0 && time.Since(lastProgressLogTime) >= pruningProofProgressLogInterval {
				elapsed := time.Since(stageStartTime)
				rate := float64(staged) / elapsed.Seconds()
				eta := time.Duration(0)
				if rate > 0 {
					eta = time.Duration(float64(totalHeaders-staged)/rate) * time.Second
				}
				log.Infof("Applying pruning point proof: staging headers progress: %d/%d (%.1f%%) elapsed=%s rate=%.0f hdr/s eta~%s",
					staged, totalHeaders, 100*float64(staged)/float64(totalHeaders), elapsed.Truncate(time.Second), rate, eta.Truncate(time.Second))
				lastProgressLogTime = time.Now()
			}
		}
	}
	err := staging.CommitAllChanges(ppm.databaseContext, stagingArea)
	if err != nil {
		return err
	}
	log.Infof("Applying pruning point proof: staged headers committed (duration=%s)", time.Since(stageStartTime).Truncate(time.Second))

	log.Infof("Applying pruning point proof: building reachability data for proof blocks")
	err = ppm.populateProofReachabilityAndHeaders(pruningPointProof, ppm.reachabilityDataStore)
	if err != nil {
		return err
	}
	log.Infof("Applying pruning point proof: built reachability data for proof blocks")

	for blockLevel, headers := range pruningPointProof.Headers {
		levelStartTime := time.Now()
		totalLevelHeaders := len(headers)
		log.Infof("Applying level %d from the pruning point proof (%d headers)", blockLevel, totalLevelHeaders)
		lastProgressLogTime := time.Now()

		var (
			parentsLookupDuration time.Duration
			setParentsDuration    time.Duration
			ghostdagDuration      time.Duration
			overrideDuration      time.Duration
			commitDuration        time.Duration
			parentsLookupCount    int
		)

		for i, header := range headers {
			stagingArea := model.NewStagingArea()

			blockHash := consensushashing.HeaderHash(header)
			if header.BlockLevel(ppm.maxBlockLevel) < blockLevel {
				return errors.Wrapf(ruleerrors.ErrPruningProofWrongBlockLevel, "block %s level is %d when it's "+
					"expected to be at least %d", blockHash, header.BlockLevel(ppm.maxBlockLevel), blockLevel)
			}

			ppm.blockHeaderStore.Stage(stagingArea, blockHash, header)

			var parents []*externalapi.DomainHash
			parentsLookupStart := time.Now()
			for _, parent := range ppm.parentsManager.ParentsAtLevel(header, blockLevel) {
				parentsLookupCount++
				_, err := ppm.ghostdagDataStores[blockLevel].Get(ppm.databaseContext, stagingArea, parent, false)
				if database.IsNotFoundError(err) {
					continue
				}
				if err != nil {
					return err
				}

				parents = append(parents, parent)
			}
			parentsLookupDuration += time.Since(parentsLookupStart)

			if len(parents) == 0 {
				if i != 0 {
					return errors.Wrapf(ruleerrors.ErrPruningProofHeaderWithNoKnownParents, "the proof header "+
						"%s is missing known parents", blockHash)
				}
				parents = append(parents, model.VirtualGenesisBlockHash)
			}

			setParentsStart := time.Now()
			err := ppm.dagTopologyManagers[blockLevel].SetParents(stagingArea, blockHash, parents)
			if err != nil {
				return err
			}
			setParentsDuration += time.Since(setParentsStart)

			ghostdagStart := time.Now()
			err = ppm.ghostdagManagers[blockLevel].GHOSTDAG(stagingArea, blockHash)
			if err != nil {
				return err
			}
			ghostdagDuration += time.Since(ghostdagStart)

			if blockLevel == 0 {
				overrideStart := time.Now()
				// Override the ghostdag data with the real blue score and blue work
				ghostdagData, err := ppm.ghostdagDataStores[0].Get(ppm.databaseContext, stagingArea, blockHash, false)
				if err != nil {
					return err
				}

				gd := externalapi.NewBlockGHOSTDAGData(
					header.BlueScore(),
					header.BlueWork(),
					ghostdagData.SelectedParent(),
					ghostdagData.MergeSetBlues(),
					ghostdagData.MergeSetReds(),
					ghostdagData.BluesAnticoneSizes(),
					ghostdagData.DynamicK(),
				)
				ppm.ghostdagDataStores[0].Stage(stagingArea, blockHash, gd, false)

				ppm.finalityStore.StageFinalityPoint(stagingArea, blockHash, model.VirtualGenesisBlockHash)
				existingStatus, statusErr := ppm.blockStatusStore.Get(ppm.databaseContext, stagingArea, blockHash)
				if statusErr != nil && !consensusDB.IsNotFoundError(statusErr) {
					return statusErr
				}
				if consensusDB.IsNotFoundError(statusErr) || existingStatus == externalapi.StatusHeaderOnly {
					ppm.blockStatusStore.Stage(stagingArea, blockHash, externalapi.StatusHeaderOnly)
				}
				overrideDuration += time.Since(overrideStart)
			}

			commitStart := time.Now()
			err = staging.CommitAllChanges(ppm.databaseContext, stagingArea)
			if err != nil {
				return err
			}
			commitDuration += time.Since(commitStart)

			if totalLevelHeaders > 0 && time.Since(lastProgressLogTime) >= pruningProofProgressLogInterval {
				processed := i + 1
				elapsed := time.Since(levelStartTime)
				rate := float64(processed) / elapsed.Seconds()
				eta := time.Duration(0)
				if rate > 0 {
					eta = time.Duration(float64(totalLevelHeaders-processed)/rate) * time.Second
				}
				log.Infof("Pruning proof apply level %d progress: %d/%d (%.1f%%) elapsed=%s rate=%.0f hdr/s eta~%s",
					blockLevel, processed, totalLevelHeaders, 100*float64(processed)/float64(totalLevelHeaders), elapsed.Truncate(time.Second), rate, eta.Truncate(time.Second))

				perHdr := func(d time.Duration) float64 {
					if processed == 0 {
						return 0
					}
					return float64(d.Microseconds()) / float64(processed)
				}
				timingSummary := fmt.Sprintf(
					"cost_us/hdr parents=%.1f setParents=%.1f ghostdag=%.1f override=%.1f commit=%.1f parentsLookups=%d",
					perHdr(parentsLookupDuration),
					perHdr(setParentsDuration),
					perHdr(ghostdagDuration),
					perHdr(overrideDuration),
					perHdr(commitDuration),
					parentsLookupCount,
				)
				log.Debugf("Pruning proof apply level %d timings: %s", blockLevel, timingSummary)

				lastProgressLogTime = time.Now()
			}
		}
		log.Infof("Finished applying level %d from the pruning point proof (headers=%d duration=%s)",
			blockLevel, totalLevelHeaders, time.Since(levelStartTime).Truncate(time.Second))
	}

	pruningPointHeader := pruningPointProof.Headers[0][len(pruningPointProof.Headers[0])-1]
	pruningPoint := consensushashing.HeaderHash(pruningPointHeader)

	stagingArea = model.NewStagingArea()
	ppm.consensusStateStore.StageTips(stagingArea, []*externalapi.DomainHash{pruningPoint})
	return staging.CommitAllChanges(ppm.databaseContext, stagingArea)
}
