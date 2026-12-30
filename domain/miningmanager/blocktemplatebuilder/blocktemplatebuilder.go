package blocktemplatebuilder

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/coinbasemanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/merkle"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionhelper"
	"github.com/QuantumDAG/QDAG/v2/domain/consensusreference"

	"github.com/QuantumDAG/QDAG/v2/util/difficulty"

	consensusexternalapi "github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	miningmanagerapi "github.com/QuantumDAG/QDAG/v2/domain/miningmanager/model"
	"github.com/pkg/errors"
)

// blockTemplateBuilder creates block templates for a miner to consume
type blockTemplateBuilder struct {
	consensusReference consensusreference.ConsensusReference
	mempool            miningmanagerapi.Mempool
	policy             policy

	coinbasePayloadScriptPublicKeyMaxLength uint8
}

// New creates a new blockTemplateBuilder
func New(consensusReference consensusreference.ConsensusReference, mempool miningmanagerapi.Mempool,
	blockMaxMass uint64, coinbasePayloadScriptPublicKeyMaxLength uint8,
) miningmanagerapi.BlockTemplateBuilder {
	return &blockTemplateBuilder{
		consensusReference: consensusReference,
		mempool:            mempool,
		policy:             policy{BlockMaxMass: blockMaxMass},

		coinbasePayloadScriptPublicKeyMaxLength: coinbasePayloadScriptPublicKeyMaxLength,
	}
}

// BuildBlockTemplate creates a block template for a miner to consume
// BuildBlockTemplate returns a new block template that is ready to be solved
// using the transactions from the passed transaction source pool and a coinbase
// that either pays to the passed address if it is not nil, or a coinbase that
// is redeemable by anyone if the passed address is nil. The nil address
// functionality is useful since there are cases such as the getblocktemplate
// RPC where external mining software is responsible for creating their own
// coinbase which will replace the one generated for the block template. Thus
// the need to have configured address can be avoided.
//
// The mempool draws the transactions: see mempool.blockCandidates.
func (btb *blockTemplateBuilder) BuildBlockTemplate(
	coinbaseData *consensusexternalapi.DomainCoinbaseData,
) (*consensusexternalapi.DomainBlockTemplate, error) {
	selectedTransactions, err := btb.mempool.BlockTransactions(btb.policy.BlockMaxMass)
	if err != nil {
		return nil, err
	}
	blockTemplate, err := btb.consensusReference.Consensus().BuildBlockTemplate(coinbaseData, selectedTransactions)

	invalidTxsErr := ruleerrors.ErrInvalidTransactionsInNewBlock{}
	if errors.As(err, &invalidTxsErr) {
		log.Debugf("consensusReference.Consensus().BuildBlock returned invalid txs in BuildBlockTemplate")
		err = btb.mempool.RemoveInvalidTransactions(&invalidTxsErr)
		if err != nil {
			// mempool.RemoveInvalidTransactions might return errors in situations that are perfectly fine in this context.
			// TODO: Once the mempool invariants are clear, this should be converted back `return nil, err`:
			// https://github.com/kaspanet/kapsad/issues/1553
			log.Debugf("Error from mempool.RemoveInvalidTransactions: %+v", err)
		}
		// We can call this recursively without worry because this should almost never happen
		return btb.BuildBlockTemplate(coinbaseData)
	}

	if err != nil {
		return nil, err
	}

	log.Debugf("Created new block template (%d transactions, target difficulty %064x)",
		len(blockTemplate.Block.Transactions), difficulty.CompactToBig(blockTemplate.Block.Header.Bits()))

	return blockTemplate, nil
}

// ModifyBlockTemplate modifies an existing block template to the requested coinbase data and updates the timestamp
func (btb *blockTemplateBuilder) ModifyBlockTemplate(newCoinbaseData *consensusexternalapi.DomainCoinbaseData,
	blockTemplateToModify *consensusexternalapi.DomainBlockTemplate,
) (*consensusexternalapi.DomainBlockTemplate, error) {
	// The first transaction is always the coinbase transaction
	coinbaseTx := blockTemplateToModify.Block.Transactions[transactionhelper.CoinbaseTransactionIndex]
	newPayload, err := coinbasemanager.ModifyCoinbasePayload(coinbaseTx.Payload, newCoinbaseData, btb.coinbasePayloadScriptPublicKeyMaxLength)
	if err != nil {
		return nil, err
	}
	coinbaseTx.Payload = newPayload
	// The blue outputs pay the merged blocks' own miners. The red reward, always the last output, pays the
	// miner of this block, so it follows the new pay address.
	if blockTemplateToModify.CoinbaseHasRedReward {
		coinbaseTx.Outputs[len(coinbaseTx.Outputs)-1].ScriptPublicKey = newCoinbaseData.ScriptPublicKey
	}

	// Update the hash merkle root according to the modified transactions
	mutableHeader := blockTemplateToModify.Block.Header.ToMutable()
	// TODO: can be optimized to O(log(#transactions)) by caching the whole merkle tree in BlockTemplate and changing only the relevant path
	mutableHeader.SetHashMerkleRoot(merkle.CalculateHashMerkleRoot(blockTemplateToModify.Block.Transactions))

	// The timestamp is left as built. The coinbase's entropy bytes are a function of this exact header
	// timestamp (see coinbasemanager.coinbaseEntropy), and ModifyCoinbasePayload rewrites only the
	// script/extra-data portion of the payload, so bumping the timestamp here would make this template
	// fail its own validation. The build-time timestamp already satisfies every timestamp rule.

	blockTemplateToModify.Block.Header = mutableHeader.ToImmutable()
	blockTemplateToModify.CoinbaseData = newCoinbaseData

	return blockTemplateToModify, nil
}
