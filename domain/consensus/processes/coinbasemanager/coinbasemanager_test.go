package coinbasemanager

import (
	"math/big"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

func TestCalcDeflationaryPeriodBlockSubsidy(t *testing.T) {
	const deflationaryPhaseDaaScore = 1000
	targetTimePerBlock := dagconfig.MainnetParams.TargetTimePerBlock
	blocksPerYear := uint64(secondsPerYear * time.Second / targetTimePerBlock)

	tests := []struct {
		name                 string
		blockDaaScore        uint64
		expectedBlockSubsidy uint64
	}{
		{"start of deflationary phase", deflationaryPhaseDaaScore, 1000000000},
		{"last block of the first year", deflationaryPhaseDaaScore + blocksPerYear - 1, 1000000000},
		{"after one year", deflationaryPhaseDaaScore + blocksPerYear, 816496580},
		{"after two years", deflationaryPhaseDaaScore + blocksPerYear*2, 666666666},
		{"after 36 years", deflationaryPhaseDaaScore + blocksPerYear*36, 676639},
		{"past the end of the table", deflationaryPhaseDaaScore + blocksPerYear*1000, 0},
	}

	for _, test := range tests {
		blockSubsidy := deflationaryPeriodBlockSubsidy(nil, targetTimePerBlock, deflationaryPhaseDaaScore, test.blockDaaScore)
		if blockSubsidy != test.expectedBlockSubsidy {
			t.Errorf("TestCalcDeflationaryPeriodBlockSubsidy: test '%s' failed. Want: %d, got: %d",
				test.name, test.expectedBlockSubsidy, blockSubsidy)
		}
	}
}

func TestAcceptedFeeFallsBackToRecordedFeeWhenInputEntriesAreMissing(t *testing.T) {
	transaction := &externalapi.DomainTransaction{
		Inputs:  []*externalapi.DomainTransactionInput{{}},
		Outputs: []*externalapi.DomainTransactionOutput{{Value: 1}},
	}
	acceptance := &externalapi.TransactionAcceptanceData{
		Transaction: transaction,
		Fee:         884000,
		IsAccepted:  true,
	}

	if got := acceptedFee(acceptance); got != acceptance.Fee {
		t.Fatalf("acceptedFee() = %d, want recorded fee %d", got, acceptance.Fee)
	}
}

func TestAcceptedFeeRecomputesWhenInputEntriesAreComplete(t *testing.T) {
	transaction := &externalapi.DomainTransaction{
		Inputs:  []*externalapi.DomainTransactionInput{{}},
		Outputs: []*externalapi.DomainTransactionOutput{{Value: 1}},
	}
	acceptance := &externalapi.TransactionAcceptanceData{
		Transaction: transaction,
		Fee:         999999,
		IsAccepted:  true,
		TransactionInputUTXOEntries: []externalapi.UTXOEntry{
			utxo.NewUTXOEntry(1, &externalapi.ScriptPublicKey{}, false, 0),
		},
	}

	if got := acceptedFee(acceptance); got != 0 {
		t.Fatalf("acceptedFee() = %d, want recomputed fee 0", got)
	}
}

func TestBuildSubsidyTable(t *testing.T) {
	deflationaryPhaseBaseSubsidy := dagconfig.MainnetParams.DeflationaryPhaseBaseSubsidy
	deflationaryPhaseCurveFactor := dagconfig.MainnetParams.DeflationaryPhaseCurveFactor
	if deflationaryPhaseBaseSubsidy != 100*constants.SompiPerQuantumDAG {
		t.Errorf("TestBuildSubsidyTable: table generation function was not updated to reflect "+
			"the new base subsidy %d. Please fix the constant above and replace subsidyByDeflationaryMonthTable "+
			"in coinbasemanager.go with the printed table", deflationaryPhaseBaseSubsidy)
	}
	coinbaseManagerInterface := New(
		nil,
		0,
		0,
		0,
		&externalapi.DomainHash{},
		0,
		deflationaryPhaseBaseSubsidy,
		deflationaryPhaseCurveFactor,
		dagconfig.MainnetParams.TargetTimePerBlock,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil)
	coinbaseManagerInstance := coinbaseManagerInterface.(*coinbaseManager)

	var subsidyTable []uint64
	for M := uint64(0); ; M++ {
		subsidy := coinbaseManagerInstance.calcDeflationaryPeriodBlockSubsidyFloatCalc(M)
		subsidyTable = append(subsidyTable, subsidy)
		if subsidy == 0 {
			break
		}
	}

	var tableStr strings.Builder
	tableStr.WriteString("\n{\t")
	for i := 0; i < len(subsidyTable); i++ {
		tableStr.WriteString(strconv.FormatUint(subsidyTable[i], 10) + ", ")
		if (i+1)%25 == 0 {
			tableStr.WriteString("\n\t")
		}
	}
	tableStr.WriteString("\n}")
	t.Logf("%s", tableStr.String())
	tableLen := len(subsidyTable)
	t.Logf("Length: %d", tableLen)
}

// singleBlockStore is a model.BlockStore fake that serves exactly one block for calcMergedBlockReward
// (the only method it needs), and panics if any other method is exercised.
type singleBlockStore struct {
	hash  externalapi.DomainHash
	block *externalapi.DomainBlock
}

func (s *singleBlockStore) Stage(*model.StagingArea, *externalapi.DomainHash, *externalapi.DomainBlock) {
	panic("not implemented")
}
func (s *singleBlockStore) IsStaged(*model.StagingArea) bool { panic("not implemented") }
func (s *singleBlockStore) UnstageAll(*model.StagingArea)    {}
func (s *singleBlockStore) Delete(*model.StagingArea, *externalapi.DomainHash) {
	panic("not implemented")
}
func (s *singleBlockStore) Count(*model.StagingArea) uint64 { panic("not implemented") }
func (s *singleBlockStore) AllBlockHashesIterator(model.DBReader) (model.BlockIterator, error) {
	panic("not implemented")
}
func (s *singleBlockStore) CacheLen() int { panic("not implemented") }
func (s *singleBlockStore) HasBlockWithoutCaching(model.DBReader, *externalapi.DomainHash) (bool, error) {
	panic("not implemented")
}
func (s *singleBlockStore) BlockWithoutCaching(model.DBReader, *externalapi.DomainHash) (*externalapi.DomainBlock, error) {
	panic("not implemented")
}
func (s *singleBlockStore) HasBlock(model.DBReader, *model.StagingArea, *externalapi.DomainHash) (bool, error) {
	panic("not implemented")
}
func (s *singleBlockStore) Blocks(model.DBReader, *model.StagingArea, []*externalapi.DomainHash) ([]*externalapi.DomainBlock, error) {
	panic("not implemented")
}
func (s *singleBlockStore) Block(_ model.DBReader, _ *model.StagingArea, blockHash *externalapi.DomainHash) (*externalapi.DomainBlock, error) {
	if !blockHash.Equal(&s.hash) {
		panic("unexpected block hash")
	}
	return s.block, nil
}

// TestCalcMergedBlockRewardPaysRegardlessOfDAAWindow is QDAG-216's regression test: every merge set block with
// valid acceptance data is paid its own subsidy, whether or not it landed in the merging block's
// difficulty-adjustment window sample.
func TestCalcMergedBlockRewardPaysRegardlessOfDAAWindow(t *testing.T) {
	const subsidy = uint64(1000000)
	const blockVersion = constants.BlockVersion

	coinbaseManagerInterface := New(
		nil, 0, 0, 255, &externalapi.DomainHash{}, 0, 0, 1,
		dagconfig.MainnetParams.TargetTimePerBlock, nil,
		nil, nil, nil, nil, nil, nil, nil)
	cbm := coinbaseManagerInterface.(*coinbaseManager)

	blockHash := *externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{1})
	payload, err := cbm.serializeCoinbasePayload(1, &externalapi.DomainCoinbaseData{
		ScriptPublicKey: &externalapi.ScriptPublicKey{Script: []byte{0xAB}, Version: 0},
	}, subsidy, [lengthOfEntropy]byte{})
	if err != nil {
		t.Fatalf("serializeCoinbasePayload: %+v", err)
	}
	block := &externalapi.DomainBlock{
		Header: blockheader.NewImmutableBlockHeader(
			blockVersion, nil, &externalapi.DomainHash{}, &externalapi.DomainHash{}, &externalapi.DomainHash{},
			0, 0, 0, 0, 0, big.NewInt(0), &externalapi.DomainHash{}),
		Transactions: []*externalapi.DomainTransaction{{Payload: payload}},
	}
	cbm.blockStore = &singleBlockStore{hash: blockHash, block: block}

	blockAcceptanceData := &externalapi.BlockAcceptanceData{BlockHash: &blockHash}

	reward, err := cbm.calcMergedBlockReward(model.NewStagingArea(), &blockHash, blockAcceptanceData)
	if err != nil {
		t.Fatalf("calcMergedBlockReward: %+v", err)
	}
	if reward != subsidy {
		t.Fatalf("calcMergedBlockReward: want the block's own subsidy %d, got %d", subsidy, reward)
	}
}

// TestCalcMergedBlockRewardReadsTheCoinbaseFromAcceptanceData pins that a merge set block's subsidy
// comes from the coinbase its acceptance data holds, without decoding the block's body: the store
// below fails any read.
func TestCalcMergedBlockRewardReadsTheCoinbaseFromAcceptanceData(t *testing.T) {
	const subsidy = uint64(777)
	const fee = uint64(5)

	coinbaseManagerInterface := New(
		nil, 0, 0, 255, &externalapi.DomainHash{}, 0, 0, 1,
		dagconfig.MainnetParams.TargetTimePerBlock, nil,
		nil, nil, nil, nil, nil, nil, nil)
	cbm := coinbaseManagerInterface.(*coinbaseManager)

	blockHash := *externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{2})
	payload, err := cbm.serializeCoinbasePayload(1, &externalapi.DomainCoinbaseData{
		ScriptPublicKey: &externalapi.ScriptPublicKey{Script: []byte{0xAB}, Version: 0},
	}, subsidy, [lengthOfEntropy]byte{})
	if err != nil {
		t.Fatalf("serializeCoinbasePayload: %+v", err)
	}
	// A different hash makes singleBlockStore panic if the body is read.
	cbm.blockStore = &singleBlockStore{hash: externalapi.DomainHash{}}

	blockAcceptanceData := &externalapi.BlockAcceptanceData{
		BlockHash: &blockHash,
		TransactionAcceptanceData: []*externalapi.TransactionAcceptanceData{
			{Transaction: &externalapi.DomainTransaction{Payload: payload}, IsAccepted: true},
			{
				Transaction: &externalapi.DomainTransaction{Inputs: []*externalapi.DomainTransactionInput{{}}},
				Fee:         fee,
				IsAccepted:  true,
			},
		},
	}

	reward, err := cbm.calcMergedBlockReward(model.NewStagingArea(), &blockHash, blockAcceptanceData)
	if err != nil {
		t.Fatalf("calcMergedBlockReward: %+v", err)
	}
	if reward != subsidy+fee {
		t.Fatalf("calcMergedBlockReward: want subsidy %d plus fee %d, got %d", subsidy, fee, reward)
	}
}

// TestNextBlockSubsidyChange follows the schedule from change to change and requires the subsidy to be constant
// between them, up to the end of the table.
func TestNextBlockSubsidyChange(t *testing.T) {
	custom := dagconfig.MainnetParams
	custom.SubsidyPerSecondByYear = []uint64{500, 500, 300, 0}
	custom.DeflationaryPhaseDaaScore, custom.PreDeflationaryPhaseBaseSubsidy = 360, 1000
	for _, test := range []struct {
		name    string
		params  dagconfig.Params
		changes int
	}{{"mainnet", dagconfig.MainnetParams, 0}, {"custom", custom, 3}} {
		daaScore, changes := uint64(0), 0
		for {
			next, subsidy, exists := NextBlockSubsidyChange(&test.params, daaScore)
			if !exists {
				break
			}
			before := BlockSubsidy(&test.params, daaScore)
			if next <= daaScore || BlockSubsidy(&test.params, next-1) != before || BlockSubsidy(&test.params, next) != subsidy || subsidy == before {
				t.Fatalf("%s: the change after %d is at %d to %d", test.name, daaScore, next, subsidy)
			}
			daaScore = next
			changes++
		}
		if BlockSubsidy(&test.params, daaScore) != 0 {
			t.Errorf("%s: the schedule ends with a subsidy of %d", test.name, BlockSubsidy(&test.params, daaScore))
		}
		if changes < 3 || test.changes > 0 && changes != test.changes {
			t.Errorf("%s: %d changes", test.name, changes)
		}
	}
}

// TestMainnetHasNoPremine pins mainnet's fair launch: the first blocks pay what every block of year one pays,
// and genesis pays nobody.
func TestMainnetHasNoPremine(t *testing.T) {
	params := &dagconfig.MainnetParams
	const firstYearSubsidy = 10 * constants.SompiPerQuantumDAG
	for _, daaScore := range []uint64{0, 1, 2, 359, 360, 361, 1_000_000} {
		if subsidy := BlockSubsidy(params, daaScore); subsidy != firstYearSubsidy {
			t.Errorf("a block with DAA score %d pays %d, want %d", daaScore, subsidy, uint64(firstYearSubsidy))
		}
	}
	for _, transaction := range params.GenesisBlock.Transactions {
		if len(transaction.Outputs) != 0 {
			t.Errorf("genesis has %d outputs", len(transaction.Outputs))
		}
	}
}
