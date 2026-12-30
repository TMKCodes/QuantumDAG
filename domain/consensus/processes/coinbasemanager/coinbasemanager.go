package coinbasemanager

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionhelper"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database"
	"github.com/pkg/errors"
)

type coinbaseManager struct {
	subsidyGenesisReward                    uint64
	preDeflationaryPhaseBaseSubsidy         uint64
	coinbasePayloadScriptPublicKeyMaxLength uint8
	genesisHash                             *externalapi.DomainHash
	deflationaryPhaseDaaScore               uint64
	deflationaryPhaseBaseSubsidy            uint64
	deflationaryPhaseCurveFactor            float64
	targetTimePerBlock                      time.Duration
	subsidyPerSecondByYear                  []uint64

	databaseContext     model.DBReader
	dagTraversalManager model.DAGTraversalManager
	ghostdagDataStore   model.GHOSTDAGDataStore
	acceptanceDataStore model.AcceptanceDataStore
	daaBlocksStore      model.DAABlocksStore
	blockStore          model.BlockStore
	pruningStore        model.PruningStore
	blockHeaderStore    model.BlockHeaderStore
}

// ExpectedCoinbaseTransactionWithAcceptanceData implements model.CoinbaseManager. blockHash always
// names an already-mined block being validated here (never a block still under construction), so
// it always has its own stored header - candidateTimestamp is passed as 0 since blockTimestamp
// will never fall back to it for this caller.
func (c *coinbaseManager) ExpectedCoinbaseTransactionWithAcceptanceData(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash, coinbaseData *externalapi.DomainCoinbaseData, acceptanceData externalapi.AcceptanceData) (expectedTransaction *externalapi.DomainTransaction, hasRedReward bool, err error) {
	return c.ExpectedCoinbaseTransactionInternal(stagingArea, blockHash, coinbaseData, acceptanceData, 0)
}

// ExpectedCoinbaseTransaction implements model.CoinbaseManager. candidateTimestamp must be the
// timestamp the caller is about to commit to blockHash's own header - required only when blockHash
// has no stored header yet (i.e. blockHash names the block currently being built - see
// blockTimestamp), which is always true for this entry point's real callers (blockBuilder).
func (c *coinbaseManager) ExpectedCoinbaseTransaction(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash,
	coinbaseData *externalapi.DomainCoinbaseData, candidateTimestamp int64,
) (expectedTransaction *externalapi.DomainTransaction, hasRedReward bool, err error) {
	acceptanceData, err := c.acceptanceDataStore.Get(c.databaseContext, stagingArea, blockHash)
	if database.IsNotFoundError(err) {
		log.Infof("ExpectedCoinbaseTransaction failed to retrieve with %s\n", blockHash)
		return nil, false, err
	}
	if err != nil {
		return nil, false, err
	}
	return c.ExpectedCoinbaseTransactionInternal(stagingArea, blockHash, coinbaseData, acceptanceData, candidateTimestamp)
}

func (c *coinbaseManager) ExpectedCoinbaseTransactionInternal(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash, coinbaseData *externalapi.DomainCoinbaseData, acceptanceData externalapi.AcceptanceData, candidateTimestamp int64) (expectedTransaction *externalapi.DomainTransaction, hasRedReward bool, err error) {
	ghostdagData, err := c.ghostdagDataStore.Get(c.databaseContext, stagingArea, blockHash, false)
	// If there's ghostdag data with trusted data we prefer it because we need the original merge set non-pruned merge set.
	if database.IsNotFoundError(err) {
		ghostdagData, err = c.ghostdagDataStore.Get(c.databaseContext, stagingArea, blockHash, true)
		if err != nil {
			return nil, false, err
		}
	}
	log.Tracef("ExpectedCoinbaseTransactionInternal: acceptanceData has %d blocks, GHOSTDAG merge set has %d blues, %d reds", len(acceptanceData), len(ghostdagData.MergeSetBlues()), len(ghostdagData.MergeSetReds()))

	// Filter acceptance data to only include blocks in the merge set
	// This ensures we only process blocks that are actually in the merge set
	// Build a set of block hashes that are in the merge set
	mergeSetHashes := make(map[string]bool)
	for _, blockHash := range ghostdagData.MergeSetBlues() {
		mergeSetHashes[blockHash.String()] = true
	}
	for _, blockHash := range ghostdagData.MergeSetReds() {
		mergeSetHashes[blockHash.String()] = true
	}

	// Filter the acceptance data to only include blocks in the merge set
	filteredAcceptanceData := make(externalapi.AcceptanceData, 0, len(acceptanceData))
	for _, blockAcceptance := range acceptanceData {
		if blockAcceptance.BlockHash != nil {
			if mergeSetHashes[blockAcceptance.BlockHash.String()] {
				filteredAcceptanceData = append(filteredAcceptanceData, blockAcceptance)
			}
		}
	}
	log.Tracef("Filtered acceptance data from %d blocks to %d blocks (merge set only)", len(acceptanceData), len(filteredAcceptanceData))

	// Each blue merge set block is paid to its own miner in its own output, in hash order so that every
	// node builds the same coinbase. The rewards of all red blocks go to the miner of the block that merges
	// them, in one output after the blue ones, as in kaspad. ModifyBlockTemplate relies on it being last.
	//
	// MergeSetBlues() returns the GHOSTDAGData's own slice, not a copy, and that data is shared with the
	// rest of this block's processing and later persisted as is. Sorting it in place would corrupt the
	// block's persisted merge set for every future reader, so a copy is sorted.
	reds := ghostdagData.MergeSetReds()
	blues := slices.Clone(ghostdagData.MergeSetBlues())
	sort.Slice(blues, func(i, j int) bool {
		return blues[i].Less(blues[j])
	})
	acceptanceDataMap := acceptanceDataFromArrayToMap(filteredAcceptanceData)
	txOuts := make([]*externalapi.DomainTransactionOutput, 0, len(blues)+1)

	// Which merge set blocks the coinbase pays is consensus, and the two sides answer it about
	// different blocks: the builder asks it of virtual, the validator asks it of the block in front of
	// it. A merge set block that drops out on one side and not the other is exactly an "Output count
	// differs" rejection, and every path below that drops one is silent or traced, so the block and the
	// reason that dropped it are collected and reported together.
	var droppedMergeSetBlocks []string
	// mergeSetBlockReward returns 0 for a block that is not paid, after noting why.
	mergeSetBlockReward := func(mergeSetBlockHash *externalapi.DomainHash) (uint64, error) {
		blockAcc := acceptanceDataMap[*mergeSetBlockHash]
		if blockAcc == nil {
			log.Warnf("No acceptance data found for merge set block %s", mergeSetBlockHash)
			droppedMergeSetBlocks = append(droppedMergeSetBlocks,
				fmt.Sprintf("%s (no acceptance data)", mergeSetBlockHash))
			return 0, nil
		}
		blockReward, err := c.calcMergedBlockReward(stagingArea, mergeSetBlockHash, blockAcc)
		if err != nil {
			return 0, err
		}
		// calcMergedBlockReward falls back to the block body for the subsidy, but acceptance data without
		// the block's coinbase pays nothing, for a red block as for a blue one.
		if len(blockAcc.TransactionAcceptanceData) == 0 || blockAcc.TransactionAcceptanceData[transactionhelper.CoinbaseTransactionIndex].Transaction == nil {
			log.Warnf("No coinbase transaction found for merge set block %s", mergeSetBlockHash)
			droppedMergeSetBlocks = append(droppedMergeSetBlocks,
				fmt.Sprintf("%s (no coinbase transaction in its acceptance data)", mergeSetBlockHash))
			return 0, nil
		}
		if blockReward == 0 {
			droppedMergeSetBlocks = append(droppedMergeSetBlocks, fmt.Sprintf("%s (no reward)", mergeSetBlockHash))
		}
		return blockReward, nil
	}

	for _, blue := range blues {
		blockReward, err := mergeSetBlockReward(blue)
		if err != nil {
			return nil, false, err
		}
		if blockReward == 0 {
			continue
		}
		// The miner is read from the blue block's own coinbase.
		_, blockCoinbaseData, _, err := c.extractCoinbaseOf(blue,
			acceptanceDataMap[*blue].TransactionAcceptanceData[transactionhelper.CoinbaseTransactionIndex].Transaction)
		if err != nil {
			return nil, false, err
		}
		txOuts = append(txOuts, &externalapi.DomainTransactionOutput{
			Value:           blockReward,
			ScriptPublicKey: blockCoinbaseData.ScriptPublicKey,
		})
	}

	redReward := uint64(0)
	for _, red := range reds {
		blockReward, err := mergeSetBlockReward(red)
		if err != nil {
			return nil, false, err
		}
		redReward += blockReward
	}
	hasRedReward = redReward > 0
	if hasRedReward {
		txOuts = append(txOuts, &externalapi.DomainTransactionOutput{
			Value:           redReward,
			ScriptPublicKey: coinbaseData.ScriptPublicKey,
		})
	}

	if len(droppedMergeSetBlocks) > 0 {
		log.Infof("Coinbase being built for %s pays nothing for %d of its %d merge set blocks: %s",
			blockHash, len(droppedMergeSetBlocks), len(blues)+len(reds),
			strings.Join(droppedMergeSetBlocks, ", "))
	}

	subsidy, err := c.CalcBlockSubsidy(stagingArea, blockHash)
	if err != nil {
		return nil, false, err
	}

	daaScore, err := c.daaBlocksStore.DAAScore(c.databaseContext, stagingArea, blockHash)
	if err != nil {
		return nil, false, err
	}
	timestamp, err := c.blockTimestamp(stagingArea, blockHash, candidateTimestamp)
	if err != nil {
		return nil, false, err
	}
	entropy := coinbaseEntropy(ghostdagData, daaScore, timestamp)
	log.Tracef("coinbaseEntropy computed for block %s: daaScore=%d candidateTimestamp=%d resolvedTimestamp=%d "+
		"entropy=%x", blockHash, daaScore, candidateTimestamp, timestamp, entropy)

	payload, err := c.serializeCoinbasePayload(ghostdagData.BlueScore(), coinbaseData, subsidy, entropy)
	if err != nil {
		return nil, false, err
	}

	log.Tracef("ExpectedCoinbaseTransactionInternal: created %d outputs", len(txOuts))
	for i, out := range txOuts {
		log.Tracef("  Expected output %d: value=%d, script=%s", i, out.Value, out.ScriptPublicKey.String())
	}

	domainTransaction := &externalapi.DomainTransaction{
		Version:      constants.MaxTransactionVersion,
		Inputs:       []*externalapi.DomainTransactionInput{},
		Outputs:      txOuts,
		LockTime:     0,
		SubnetworkID: subnetworks.SubnetworkIDCoinbase,
		Gas:          0,
		Payload:      payload,
	}
	return domainTransaction, hasRedReward, nil
}

// blockTimestamp returns blockHash's own header timestamp (milliseconds), for folding into coinbase
// entropy. blockHash may have no stored header yet (model.VirtualBlockHash during block building, or
// a test harness's temporary placeholder), in which case blockHash necessarily *is* the block
// currently being built, and candidateTimestamp - the timestamp the builder is about to commit to
// that block's own header - is the correct answer instead.
func (c *coinbaseManager) blockTimestamp(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash, candidateTimestamp int64) (int64, error) {
	header, err := c.blockHeaderStore.BlockHeader(c.databaseContext, stagingArea, blockHash)
	if database.IsNotFoundError(err) {
		return candidateTimestamp, nil
	}
	if err != nil {
		return 0, err
	}
	return header.TimeInMilliseconds(), nil
}

func acceptanceDataFromArrayToMap(acceptanceData externalapi.AcceptanceData) map[externalapi.DomainHash]*externalapi.BlockAcceptanceData {
	acceptanceDataMap := make(map[externalapi.DomainHash]*externalapi.BlockAcceptanceData, len(acceptanceData))
	for _, blockAcceptanceData := range acceptanceData {
		acceptanceDataMap[*blockAcceptanceData.BlockHash] = blockAcceptanceData
	}
	return acceptanceDataMap
}

// CalcBlockSubsidy returns the subsidy amount a block at the provided blue score
// should have. This is mainly used for determining how much the coinbase for
// newly generated blocks awards as well as validating the coinbase for blocks
// has the expected value.
func (c *coinbaseManager) CalcBlockSubsidy(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash) (uint64, error) {
	if blockHash.Equal(c.genesisHash) {
		return c.subsidyGenesisReward, nil
	}
	blockDaaScore, err := c.daaBlocksStore.DAAScore(c.databaseContext, stagingArea, blockHash)
	if err != nil {
		return 0, err
	}
	if blockDaaScore < c.deflationaryPhaseDaaScore {
		return c.preDeflationaryPhaseBaseSubsidy, nil
	}
	return deflationaryPeriodBlockSubsidy(c.subsidyPerSecondByYear, c.targetTimePerBlock, c.deflationaryPhaseDaaScore, blockDaaScore), nil
}

// BlockSubsidy is the coinbase subsidy a block at the given DAA score pays, as a pure function of
// the network parameters. It is the same calculation CalcBlockSubsidy performs, without needing a
// consensus instance or a database, so tools can compute expected emission over a range of DAA
// scores rather than reimplementing the schedule and drifting from it.
func BlockSubsidy(params *dagconfig.Params, blockDAAScore uint64) uint64 {
	if blockDAAScore < params.DeflationaryPhaseDaaScore {
		return params.PreDeflationaryPhaseBaseSubsidy
	}
	return deflationaryPeriodBlockSubsidy(params.SubsidyPerSecondByYear, params.TargetTimePerBlock, params.DeflationaryPhaseDaaScore, blockDAAScore)
}

// NextBlockSubsidyChange returns the DAA score above blockDAAScore from which blocks pay another subsidy, and that
// subsidy. There is none at the end of the schedule.
func NextBlockSubsidyChange(params *dagconfig.Params, blockDAAScore uint64) (daaScore, subsidy uint64, exists bool) {
	if blockDAAScore < params.DeflationaryPhaseDaaScore {
		return params.DeflationaryPhaseDaaScore, BlockSubsidy(params, params.DeflationaryPhaseDaaScore), true
	}
	blocksPerYear := uint64(secondsPerYear * time.Second / params.TargetTimePerBlock)
	yearTable := params.SubsidyPerSecondByYear
	if yearTable == nil {
		yearTable = subsidyByDeflationaryYearTable
	}
	current := BlockSubsidy(params, blockDAAScore)
	for year := (blockDAAScore-params.DeflationaryPhaseDaaScore)/blocksPerYear + 1; year < uint64(len(yearTable)); year++ {
		daaScore = params.DeflationaryPhaseDaaScore + year*blocksPerYear
		if subsidy = BlockSubsidy(params, daaScore); subsidy != current {
			return daaScore, subsidy, true
		}
	}
	return 0, 0, false
}

// secondsPerYear is a year of 365.25 days.
const secondsPerYear = 31_557_600

// deflationaryPeriodBlockSubsidy returns the subsidy of a block in the deflationary phase. The year
// is counted in blocks from the start of the phase, and perSecondByYear, or when it is nil
// subsidyByDeflationaryYearTable, gives the emission per second, scaled here to one block's share. Integer arithmetic only, so every platform
// pays the same amount.
func deflationaryPeriodBlockSubsidy(perSecondByYear []uint64, targetTimePerBlock time.Duration,
	deflationaryPhaseDaaScore uint64, blockDaaScore uint64,
) uint64 {
	blocksPerYear := uint64(secondsPerYear * time.Second / targetTimePerBlock)
	year := (blockDaaScore - deflationaryPhaseDaaScore) / blocksPerYear
	if perSecondByYear == nil {
		perSecondByYear = subsidyByDeflationaryYearTable
	}
	return deflationaryPeriodBlockSubsidyFromTable(perSecondByYear, year, targetTimePerBlock)
}

func deflationaryPeriodBlockSubsidyFromTable(table []uint64, year uint64, targetTimePerBlock time.Duration) uint64 {
	if year >= uint64(len(table)) {
		year = uint64(len(table) - 1)
	}
	return table[year] * uint64(targetTimePerBlock) / uint64(time.Second)
}

/*
This table was pre-calculated by calling `calcDeflationaryPeriodBlockSubsidyFloatCalc` for all years until reaching 0 subsidy.
To regenerate this table, run `TestBuildSubsidyTable` in coinbasemanager_test.go (note the `deflationaryPhaseBaseSubsidy` therein)
*/
var subsidyByDeflationaryYearTable = []uint64{
	10000000000, 8164965809, 6666666666, 5443310539, 4444444444, 3628873693, 2962962962, 2419249128, 1975308641, 1612832752, 1316872427, 1075221834, 877914951, 716814556, 585276634, 477876371, 390184423, 318584247, 260122948, 212389498, 173415299, 141592998, 115610199, 94395332, 77073466,
	62930221, 51382310, 41953481, 34254873, 27968987, 22836582, 18645991, 15224388, 12430661, 10149592, 8287107, 6766394, 5524738, 4510929, 3683158, 3007286, 2455439, 2004857, 1636959, 1336571, 1091306, 891047, 727537, 594031, 485025,
	396021, 323350, 264014, 215566, 176009, 143711, 117339, 95807, 78226, 63871, 52150, 42581, 34767, 28387, 23178, 18924, 15452, 12616, 10301, 8411, 6867, 5607, 4578, 3738, 3052,
	2492, 2034, 1661, 1356, 1107, 904, 738, 602, 492, 401, 328, 267, 218, 178, 145, 119, 97, 79, 64, 52, 43, 35, 28, 23, 19,
	15, 12, 10, 8, 6, 5, 4, 3, 3, 2, 2, 1, 1, 1, 0,
}

func (c *coinbaseManager) calcDeflationaryPeriodBlockSubsidyFloatCalc(year uint64) uint64 {
	baseSubsidy := c.deflationaryPhaseBaseSubsidy
	curve := c.deflationaryPhaseCurveFactor // default 2
	subsidy := float64(baseSubsidy) / math.Pow(1.5, float64(year)/curve)
	return uint64(subsidy)
}

func acceptedFee(txAcceptance *externalapi.TransactionAcceptanceData) uint64 {
	if txAcceptance == nil || !txAcceptance.IsAccepted || txAcceptance.Transaction == nil {
		return 0
	}
	if len(txAcceptance.Transaction.Inputs) == 0 {
		return 0 // coinbase
	}
	// Acceptance data written by older or interrupted resolution paths can be missing the
	// input entries. Keep the recorded fee in that case so block creation does not build a
	// fee-less coinbase that a later complete resolution will reject. When all entries are
	// present, recompute from the UTXOs so a stale recorded Fee cannot create a disagreement.
	if len(txAcceptance.TransactionInputUTXOEntries) != len(txAcceptance.Transaction.Inputs) {
		return txAcceptance.Fee
	}
	var totalIn uint64
	for _, entry := range txAcceptance.TransactionInputUTXOEntries {
		if entry == nil {
			return txAcceptance.Fee
		}
		totalIn += entry.Amount()
	}
	var totalOut uint64
	for _, out := range txAcceptance.Transaction.Outputs {
		totalOut += out.Value
	}
	if totalIn < totalOut {
		return 0
	}
	return totalIn - totalOut
}

// calcMergedBlockReward computes the subsidy+fees a merge set block earns for being merged. Every
// merge set block with acceptance data earns it, whether or not it landed in the merging block's
// difficulty-adjustment window (QDAG-216).
func (c *coinbaseManager) calcMergedBlockReward(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash,
	blockAcceptanceData *externalapi.BlockAcceptanceData,
) (uint64, error) {
	if !blockHash.Equal(blockAcceptanceData.BlockHash) {
		return 0, errors.Errorf("blockAcceptanceData.BlockHash is expected to be %s but got %s",
			blockHash, blockAcceptanceData.BlockHash)
	}

	totalFees := uint64(0)
	for _, txAcceptanceData := range blockAcceptanceData.TransactionAcceptanceData {
		totalFees += acceptedFee(txAcceptanceData)
	}

	coinbaseTransaction, err := c.mergedBlockCoinbase(stagingArea, blockHash, blockAcceptanceData)
	if err != nil {
		return 0, err
	}
	_, _, subsidy, err := c.extractCoinbaseOf(blockHash, coinbaseTransaction)
	if err != nil {
		return 0, err
	}

	return subsidy + totalFees, nil
}

// mergedBlockCoinbase returns the coinbase of the merge set block blockHash. Its acceptance data
// already holds it: applyMergeSetBlocks records every transaction of the block, in the block's order,
// so the first is the coinbase. ExpectedCoinbaseTransactionInternal reads the miner's script public
// key from that same transaction.
//
// Reading the subsidy from the block body instead decoded the whole block, every signature in it, for
// each block in each merge set validated, only to read eight bytes of its coinbase's payload. The body
// is read only when the acceptance data has no transactions; the coinbase then pays nothing to that
// block either way, but the read keeps the error it always returned for a missing body.
func (c *coinbaseManager) mergedBlockCoinbase(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash,
	blockAcceptanceData *externalapi.BlockAcceptanceData,
) (*externalapi.DomainTransaction, error) {
	if len(blockAcceptanceData.TransactionAcceptanceData) > transactionhelper.CoinbaseTransactionIndex {
		coinbase := blockAcceptanceData.TransactionAcceptanceData[transactionhelper.CoinbaseTransactionIndex]
		if coinbase != nil && coinbase.Transaction != nil {
			return coinbase.Transaction, nil
		}
	}
	block, err := c.blockStore.Block(c.databaseContext, stagingArea, blockHash)
	if err != nil {
		return nil, err
	}
	return block.Transactions[transactionhelper.CoinbaseTransactionIndex], nil
}

// New instantiates a new CoinbaseManager
func New(
	databaseContext model.DBReader,

	subsidyGenesisReward uint64,
	preDeflationaryPhaseBaseSubsidy uint64,
	coinbasePayloadScriptPublicKeyMaxLength uint8,
	genesisHash *externalapi.DomainHash,
	deflationaryPhaseDaaScore uint64,
	deflationaryPhaseBaseSubsidy uint64,
	defaultdeflationaryPhaseCurveFactor float64,
	targetTimePerBlock time.Duration,
	subsidyPerSecondByYear []uint64,
	dagTraversalManager model.DAGTraversalManager,
	ghostdagDataStore model.GHOSTDAGDataStore,
	acceptanceDataStore model.AcceptanceDataStore,
	daaBlocksStore model.DAABlocksStore,
	blockStore model.BlockStore,
	pruningStore model.PruningStore,
	blockHeaderStore model.BlockHeaderStore,
) model.CoinbaseManager {
	return &coinbaseManager{
		databaseContext: databaseContext,

		subsidyGenesisReward:                    subsidyGenesisReward,
		preDeflationaryPhaseBaseSubsidy:         preDeflationaryPhaseBaseSubsidy,
		coinbasePayloadScriptPublicKeyMaxLength: coinbasePayloadScriptPublicKeyMaxLength,
		genesisHash:                             genesisHash,
		deflationaryPhaseDaaScore:               deflationaryPhaseDaaScore,
		deflationaryPhaseBaseSubsidy:            deflationaryPhaseBaseSubsidy,
		deflationaryPhaseCurveFactor:            defaultdeflationaryPhaseCurveFactor,
		targetTimePerBlock:                      targetTimePerBlock,
		subsidyPerSecondByYear:                  subsidyPerSecondByYear,

		dagTraversalManager: dagTraversalManager,
		ghostdagDataStore:   ghostdagDataStore,
		acceptanceDataStore: acceptanceDataStore,
		daaBlocksStore:      daaBlocksStore,
		blockStore:          blockStore,
		pruningStore:        pruningStore,
		blockHeaderStore:    blockHeaderStore,
	}
}
