package explorer

import (
	"encoding/hex"
	"math"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
)

const (
	maxBlocksInRange                = 5000
	maxBlocksInRangeWithTransaction = 100
	maxScoreRange                   = 10_000
	maxScoreRangeWithTransactions   = 100
)

// maxAgeOf is how long an answer about blocks up to blueScore may be cached: near the tip they still change.
func maxAgeOf(blueScore, tip uint64) int {
	switch {
	case blueScore+20 > tip:
		return 1
	case blueScore+60 > tip:
		return 10
	default:
		return 600
	}
}

// tipScore is the blue score of the last block of the index.
func tipScore(view *View) (uint64, error) {
	state, err := view.State()
	if err != nil || state == nil {
		return 0, err
	}
	return state.CursorBlueScore, nil
}

// findBlock looks for a block in the index, among the announced ones and at the node, in this order. It returns nil
// when nobody knows it.
func (e *Explorer) findBlock(c *call, hash Hash, withTransactions bool) (block *fullBlock, fromNode bool, err error) {
	record, err := c.view.Block(hash)
	if err != nil {
		return nil, false, err
	}
	if record != nil {
		block := &fullBlock{hash: hash, record: record}
		if withTransactions {
			for _, id := range record.TransactionIDs {
				transaction, err := lookup(c.view, transactionKey(id, partBody), decodeTransaction)
				if err != nil {
					return nil, false, err
				}
				if transaction == nil {
					return nil, false, notFound("Transaction %s of the block is missing", id)
				}
				block.transactions = append(block.transactions, transaction)
			}
		}
		return block, false, nil
	}
	if block := e.tips.block(hash); block != nil {
		return block, true, nil
	}
	block, err = blockFromNode(c.Context(), e.node, hash)
	return block, true, err
}

// renderFoundBlock is renderBlock with the block's place in the DAG.
func (e *Explorer) renderFoundBlock(view *View, block *fullBlock, tip uint64) (*blockJSON, error) {
	rendered := e.renderBlock(block.hash, block.record, block.transactions)
	children, err := view.Children(block.hash)
	if err != nil {
		return nil, err
	}
	rendered.VerboseData.ChildrenHashes = hexes(children)

	chain, err := view.ChainBlock(block.record.Header.BlueScore(), block.hash)
	if err != nil {
		return nil, err
	}
	rendered.VerboseData.IsChainBlock = chain != nil
	merge, err := view.Merge(block.hash)
	if err != nil {
		return nil, err
	}
	extra := &blockExtraJSON{}
	mergedAt := uint64(math.MaxUint64)
	if merge != nil {
		extra.MergedBy, extra.IsRed, mergedAt = merge.ChainBlock.String(), merge.IsRed, merge.ChainBlockBlueScore
	}
	if chain != nil {
		mergedAt = chain.BlueScore
	}
	if mergedAt <= tip {
		extra.Confirmations = tip - mergedAt + 1
	}
	if len(block.transactions) > 0 {
		extra.MinerAddress, extra.MinerData = e.minerOf(block.hash, block.transactions[0])
	}
	rendered.Explorer = extra
	return rendered, nil
}

func (e *Explorer) getBlock(c *call) (*answer, error) {
	hash, err := c.hash("hash")
	if err != nil {
		return nil, err
	}
	block, fromNode, err := e.findBlock(c, hash, true)
	if err != nil {
		return nil, err
	}
	if block == nil {
		return nil, &apiError{status: 404, message: "Block not found", maxAge: 1}
	}
	tip, err := tipScore(c.view)
	if err != nil {
		return nil, err
	}
	rendered, err := e.renderFoundBlock(c.view, block, tip)
	if err != nil {
		return nil, err
	}
	return &answer{value: rendered, maxAge: maxAgeOf(block.record.Header.BlueScore(), tip), fromNode: fromNode}, nil
}

type blocksJSON struct {
	BlockHashes []string     `json:"blockHashes"`
	Blocks      []*blockJSON `json:"blocks"`
}

// getBlocks asks the node, which knows the DAG's order behind any block.
func (e *Explorer) getBlocks(c *call) (*answer, error) {
	lowHash, err := ParseHash(c.text("lowHash", ""))
	if err != nil {
		return nil, badRequest("lowHash has to be a block's hash")
	}
	includeBlocks, err := c.boolean("includeBlocks", false)
	if err != nil {
		return nil, err
	}
	includeTransactions, err := c.boolean("includeTransactions", false)
	if err != nil {
		return nil, err
	}
	response, err := nodeCall(c.Context(), e.node, func(client *rpcclient.RPCClient) (*appmessage.GetBlocksResponseMessage, error) {
		return client.GetBlocks(lowHash.String(), includeBlocks, includeBlocks && includeTransactions)
	})
	if err != nil {
		return nil, nodeError(err, 404)
	}
	result := &blocksJSON{BlockHashes: response.BlockHashes}
	tip, err := tipScore(c.view)
	if err != nil {
		return nil, err
	}
	for _, rpcBlock := range response.Blocks {
		transactionIDs := rpcBlock.VerboseData.TransactionIDs
		block, err := fullBlockOf(rpcBlock)
		if err != nil {
			return nil, err
		}
		rendered, err := e.renderFoundBlock(c.view, block, tip)
		if err != nil {
			return nil, err
		}
		rendered.VerboseData.TransactionIDs = transactionIDs
		result.Blocks = append(result.Blocks, rendered)
	}
	return &answer{value: result, maxAge: 3, fromNode: true}, nil
}

func (e *Explorer) renderBlocks(c *call, hashes []ScoredHash, includeTransactions bool, tip uint64) ([]*blockJSON, error) {
	blocks := make([]*blockJSON, 0, len(hashes))
	for _, scored := range hashes {
		block, _, err := e.findBlock(c, scored.Hash, includeTransactions)
		if err != nil {
			return nil, err
		}
		if block == nil {
			continue
		}
		rendered, err := e.renderFoundBlock(c.view, block, tip)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, rendered)
	}
	return blocks, nil
}

func (e *Explorer) getBlocksFromBlueScore(c *call) (*answer, error) {
	blueScore, err := c.requiredNumber("blueScore")
	if err != nil {
		return nil, err
	}
	includeTransactions, err := c.boolean("includeTransactions", false)
	if err != nil {
		return nil, err
	}
	hashes, err := c.view.BlocksByBlueScore(blueScore, blueScore, false, maxBlocksInRange)
	if err != nil {
		return nil, err
	}
	tip, err := tipScore(c.view)
	if err != nil {
		return nil, err
	}
	blocks, err := e.renderBlocks(c, hashes, includeTransactions, tip)
	return &answer{value: blocks, maxAge: rangeMaxAge(blueScore, tip)}, err
}

// rangeMaxAge is maxAgeOf for lists, to which a block can still be added.
func rangeMaxAge(blueScore, tip uint64) int {
	switch {
	case blueScore+20 > tip:
		return 0
	case blueScore+100 > tip:
		return 10
	default:
		return 600
	}
}

func scoreRange(c *call, longest uint64) (from, to uint64, err error) {
	if from, err = c.requiredNumber("fromBlueScore"); err != nil {
		return 0, 0, err
	}
	if to, err = c.requiredNumber("toBlueScore"); err != nil {
		return 0, 0, err
	}
	if from > to {
		return 0, 0, badRequest("fromBlueScore must be <= toBlueScore")
	}
	if to-from > longest {
		return 0, 0, badRequest("Range too large. Maximum %d blueScore difference allowed", longest)
	}
	return from, to, nil
}

func (e *Explorer) getBlocksRange(c *call) (*answer, error) {
	includeTransactions, err := c.boolean("includeTransactions", false)
	if err != nil {
		return nil, err
	}
	longest, most := uint64(maxScoreRange), uint64(maxBlocksInRange)
	if includeTransactions {
		longest, most = maxScoreRangeWithTransactions, maxBlocksInRangeWithTransaction
	}
	from, to, err := scoreRange(c, longest)
	if err != nil {
		return nil, err
	}
	limit, err := c.number("limit", 1000, 1, maxBlocksInRange)
	if err != nil {
		return nil, err
	}
	hashes, err := c.view.BlocksByBlueScore(from, to, false, int(min(limit, most)))
	if err != nil {
		return nil, err
	}
	tip, err := tipScore(c.view)
	if err != nil {
		return nil, err
	}
	blocks, err := e.renderBlocks(c, hashes, includeTransactions, tip)
	return &answer{value: blocks, maxAge: rangeMaxAge(to, tip)}, err
}

type payloadJSON struct {
	TransactionID string `json:"txId"`
	Payload       string `json:"payload"`
}

type lightweightBlockJSON struct {
	BlockHash  string        `json:"blockHash"`
	BlueScore  uint64        `json:"blueScore"`
	Timestamp  int64         `json:"timestamp"`
	Difficulty float64       `json:"difficulty"`
	Payloads   []payloadJSON `json:"payloads"`
}

func (e *Explorer) getBlocksRangeLightweight(c *call) (*answer, error) {
	from, to, err := scoreRange(c, maxScoreRange)
	if err != nil {
		return nil, err
	}
	limit, err := c.number("limit", 1000, 1, maxBlocksInRange)
	if err != nil {
		return nil, err
	}
	hashes, err := c.view.BlocksByBlueScore(from, to, false, int(limit))
	if err != nil {
		return nil, err
	}
	tip, err := tipScore(c.view)
	if err != nil {
		return nil, err
	}
	blocks := make([]*lightweightBlockJSON, 0, len(hashes))
	for _, scored := range hashes {
		block, _, err := e.findBlock(c, scored.Hash, true)
		if err != nil {
			return nil, err
		}
		if block == nil {
			continue
		}
		header := block.record.Header
		light := &lightweightBlockJSON{
			BlockHash: scored.Hash.String(), BlueScore: header.BlueScore(), Timestamp: header.TimeInMilliseconds(),
			Difficulty: difficultyOf(e.params.PowMax, header.Bits()), Payloads: []payloadJSON{},
		}
		for i, transaction := range block.transactions {
			if len(transaction.Payload) > 0 {
				light.Payloads = append(light.Payloads, payloadJSON{
					TransactionID: block.record.TransactionIDs[i].String(), Payload: hex.EncodeToString(transaction.Payload),
				})
			}
		}
		blocks = append(blocks, light)
	}
	return &answer{value: blocks, maxAge: rangeMaxAge(to, tip)}, nil
}

// getLatestBlocks lists blocks by blue score, newest first, with the ones that are not merged yet on top.
func (e *Explorer) getLatestBlocks(c *call) (*answer, error) {
	limit, err := c.number("limit", 50, 1, 500)
	if err != nil {
		return nil, err
	}
	before, err := c.number("beforeBlueScore", 0, 0, math.MaxInt64)
	if err != nil {
		return nil, err
	}
	blocks := make([]*blockSummaryJSON, 0, limit)
	seen := make(map[Hash]struct{})
	highest := uint64(math.MaxInt64)
	if before > 0 {
		highest = before - 1
	}
	for _, block := range e.tips.newest(int(limit)) {
		if block.record.Header.BlueScore() > highest {
			continue
		}
		seen[block.hash] = struct{}{}
		summary := e.summarize(block.hash, block.record, firstOf(block.transactions))
		chain, err := c.view.ChainBlock(block.record.Header.BlueScore(), block.hash)
		if err != nil {
			return nil, err
		}
		summary.IsChainBlock = chain != nil
		blocks = append(blocks, summary)
	}
	hashes, err := c.view.BlocksByBlueScore(0, highest, true, int(limit))
	if err != nil {
		return nil, err
	}
	for _, scored := range hashes {
		if _, ok := seen[scored.Hash]; ok {
			continue
		}
		summary, err := e.summarizeIndexed(c.view, scored.Hash)
		if err != nil {
			return nil, err
		}
		if summary != nil {
			blocks = append(blocks, summary)
		}
	}
	sortBlocks(blocks)
	return &answer{value: blocks[:min(len(blocks), int(limit))]}, nil
}

func firstOf(transactions []*externalapi.DomainTransaction) *externalapi.DomainTransaction {
	if len(transactions) == 0 {
		return nil
	}
	return transactions[0]
}
