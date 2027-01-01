// Package dagtest has network parameters for tests.
package dagtest

import (
	"encoding/hex"
	"math/big"

	"github.com/QuantumDAG/QDAG/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/blockheader"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/merkle"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/muhash"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/transactionhelper"
	"github.com/QuantumDAG/QDAG/domain/dagconfig"
)

// genesisPayload is the coinbase payload of the genesis mainnet had before its launch was planned.
const genesisPayload = "000000000000000000e1f50500000000000001000000000000000000000146a151f8a4e4591c45e835dfca4ac99a738a54a4" +
	"5a655175616e74756d44414720697320746865726520666f7220796f752c20646563656e7472616c697a6564206f70656e206c6f77" +
	"20656e7472792063727970746f20696e2074686520776f726c642c20796f752061726520746865726520666f72205175616e74756d4441472e"

// testnetGenesisPayload is the coinbase payload of the genesis testnet had until 2 January 2027. Its text is
// "quantumdag-testnet".
const testnetGenesisPayload = "000000000000000000e1f50500000000000001007175616e74756d6461672d746573746e6574"

var (
	genesisBlock        = makeGenesisBlock(genesisPayload, 1709371763896, 0x1e7fffff, 83330)
	testnetGenesisBlock = makeGenesisBlock(testnetGenesisPayload, 1798727926000, 0x1f0346dc, 30890)
)

func makeGenesisBlock(payloadHex string, timestamp int64, bits uint32, nonce uint64) *externalapi.DomainBlock {
	payload, err := hex.DecodeString(payloadHex)
	if err != nil {
		panic(err)
	}
	transactions := []*externalapi.DomainTransaction{transactionhelper.NewSubnetworkTransaction(0,
		[]*externalapi.DomainTransactionInput{}, []*externalapi.DomainTransactionOutput{},
		&subnetworks.SubnetworkIDCoinbase, 0, payload)}
	return &externalapi.DomainBlock{
		Header: blockheader.NewImmutableBlockHeader(0, []externalapi.BlockLevelParents{},
			merkle.CalculateHashMerkleRoot(transactions), &externalapi.DomainHash{},
			externalapi.NewDomainHashFromByteArray(muhash.EmptyMuHashHash.AsArray()),
			timestamp, bits, nonce, 0, 0, big.NewInt(0), &externalapi.DomainHash{}),
		Transactions: transactions,
	}
}

// MainnetParams returns mainnet's parameters with a genesis of the past, for tests that build a DAG.
//
// Mainnet's own genesis does not work for them. Its time is the launch, and until then no block on top of it is
// valid. It is also replaced shortly before the launch, and a new genesis changes the hash of every block a test
// builds, and with it the shape of the DAGs that tests make from fixed seeds. This one stays, so these tests do
// the same before, during and after the launch.
func MainnetParams() dagconfig.Params {
	params := dagconfig.MainnetParams
	params.GenesisBlock = genesisBlock
	params.GenesisHash = consensushashing.BlockHash(genesisBlock)
	return params
}

// TestnetParams returns testnet's parameters with its genesis and launch phase from before it was restarted to
// rehearse mainnet's launch, for the same reasons. The launch phase, which simnet still has, is part of every block
// hash too, and a network definition can have one, so it stays tested.
func TestnetParams() dagconfig.Params {
	params := dagconfig.TestnetParams
	params.GenesisBlock = testnetGenesisBlock
	params.GenesisHash = consensushashing.BlockHash(testnetGenesisBlock)
	params.PreDeflationaryPhaseBaseSubsidy = dagconfig.SimnetParams.PreDeflationaryPhaseBaseSubsidy
	params.DeflationaryPhaseDaaScore = dagconfig.SimnetParams.DeflationaryPhaseDaaScore
	return params
}
