package rpchandlers

import (
	"cmp"
	"container/heap"
	"slices"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/app/rpc/rpccontext"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
	"github.com/pkg/errors"
)

const (
	defaultLatestBlocksLimit = 50
	maxLatestBlocksLimit     = 500
	maxBlueScoresPerAnswer   = 1000
	// maxBlocksWithTransactions and maxBlueScoresWithTransactions are the same limits for answers with whole blocks.
	maxBlocksWithTransactions     = 100
	maxBlueScoresWithTransactions = 100
	// blocksByteBudget is about the size after which an answer with whole blocks is cut short.
	blocksByteBudget = 32 << 20
	// blueScoreSearchMargin is how much earlier than the range the search for merged blocks starts. A block can have
	// a slightly higher blue score than the chain block that merges it, as each is colored with its own k.
	blueScoreSearchMargin = 100
)

type scoredBlock struct {
	hash      *externalapi.DomainHash
	blueScore uint64
}

// HandleGetLatestBlocks handles the respectively named RPC command
func HandleGetLatestBlocks(context *rpccontext.Context, _ *router.Router, request appmessage.Message) (appmessage.Message, error) {
	getLatestBlocksRequest := request.(*appmessage.GetLatestBlocksRequestMessage)
	limit := getLatestBlocksRequest.Limit
	if limit == 0 {
		limit = defaultLatestBlocksLimit
	}
	limit = min(limit, maxLatestBlocksLimit)
	if getLatestBlocksRequest.IncludeTransactions {
		limit = min(limit, maxBlocksWithTransactions)
	}
	latest, err := latestBlocks(context.Domain.Consensus(), int(limit))
	if err != nil {
		return nil, err
	}
	response := &appmessage.GetLatestBlocksResponseMessage{}
	size := 0
	for _, scored := range latest {
		block, blockSize, err := rpcBlock(context, scored.hash, getLatestBlocksRequest.IncludeTransactions)
		if err != nil {
			return nil, err
		}
		if block == nil {
			continue
		}
		response.Blocks = append(response.Blocks, block)
		if size += blockSize; size >= blocksByteBudget {
			break
		}
	}
	return response, nil
}

// HandleGetBlocksByBlueScore handles the respectively named RPC command
func HandleGetBlocksByBlueScore(context *rpccontext.Context, _ *router.Router, request appmessage.Message) (appmessage.Message, error) {
	getBlocksByBlueScoreRequest := request.(*appmessage.GetBlocksByBlueScoreRequestMessage)
	from, to := getBlocksByBlueScoreRequest.FromBlueScore, getBlocksByBlueScoreRequest.ToBlueScore
	if to == 0 {
		to = from
	}
	if to < from {
		return &appmessage.GetBlocksByBlueScoreResponseMessage{
			Error: appmessage.RPCErrorf("toBlueScore %d is below fromBlueScore %d", to, from),
		}, nil
	}

	response := &appmessage.GetBlocksByBlueScoreResponseMessage{}
	scores := uint64(maxBlueScoresPerAnswer)
	if getBlocksByBlueScoreRequest.IncludeTransactions {
		scores = maxBlueScoresWithTransactions
	}
	if to-from >= scores {
		// Not further than there are blocks, or a client that asks for everything would never be done.
		highest, err := highestBlueScore(context.Domain.Consensus())
		if err != nil {
			return nil, err
		}
		if to = from + scores - 1; to < highest {
			response.NextBlueScore = to + 1
		}
	}
	blocks, err := blocksByBlueScore(context.Domain.Consensus(), from, to, context.Config.ActiveNetParams.MergeDepth)
	if err != nil {
		if database.IsNotFoundError(err) {
			response.NextBlueScore = 0
			response.Error = appmessage.RPCErrorf("Blocks were pruned meanwhile, ask again: %s", err)
			return response, nil
		}
		return nil, err
	}
	size, last := 0, from
	for _, scored := range blocks {
		// The blocks of one blue score stay together, so that the client can go on with the next one.
		if size >= blocksByteBudget && scored.blueScore != last {
			response.NextBlueScore = scored.blueScore
			break
		}
		block, blockSize, err := rpcBlock(context, scored.hash, getBlocksByBlueScoreRequest.IncludeTransactions)
		if err != nil {
			return nil, err
		}
		if block == nil {
			continue
		}
		response.Blocks = append(response.Blocks, block)
		size, last = size+blockSize, scored.blueScore
	}
	return response, nil
}

func highestBlueScore(consensus externalapi.Consensus) (uint64, error) {
	latest, err := latestBlocks(consensus, 1)
	if err != nil || len(latest) == 0 {
		return 0, err
	}
	return latest[0].blueScore, nil
}

// blocksByBlueScore returns the blocks from one blue score to another, lowest first. There is no index of blue
// scores. The selected chain is ordered by them, and every other block is merged by a chain block that is higher up
// by no more than the merge depth.
func blocksByBlueScore(consensus externalapi.Consensus, from, to, mergeDepth uint64) ([]scoredBlock, error) {
	found := make(map[externalapi.DomainHash]uint64)
	add := func(hash *externalapi.DomainHash, blueScore uint64) {
		if from <= blueScore && blueScore <= to {
			found[*hash] = blueScore
		}
	}
	current, err := consensus.GetSelectedChainBlockByBlueScore(from - min(from, blueScoreSearchMargin))
	if err != nil {
		return nil, err
	}
	info, err := consensus.GetBlockInfo(current)
	if err != nil {
		return nil, err
	}
	add(current, info.BlueScore)

	const chainBlocksPerStep = 200
	for blueScore := uint64(0); blueScore <= to+mergeDepth; {
		updates, err := consensus.GetSelectedChainUpdates(current, chainBlocksPerStep)
		if err != nil {
			return nil, err
		}
		if len(updates.Added) == 0 {
			break
		}
		for _, chainBlock := range updates.Added {
			info, err := consensus.GetBlockInfo(chainBlock)
			if err != nil {
				return nil, err
			}
			blueScore = info.BlueScore
			add(chainBlock, blueScore)
			for _, merged := range slices.Concat(info.MergeSetBlues, info.MergeSetReds) {
				if merged.Equal(info.SelectedParent) {
					continue // a chain block, which was added on its own
				}
				mergedInfo, err := consensus.GetBlockInfo(merged)
				if err != nil {
					return nil, err
				}
				if mergedInfo.HasBody() {
					add(merged, mergedInfo.BlueScore)
				}
			}
		}
		current = updates.Added[len(updates.Added)-1]
	}

	// The blocks that no chain block has merged yet
	latest, err := latestBlocks(consensus, maxLatestBlocksLimit)
	if err != nil {
		return nil, err
	}
	for _, scored := range latest {
		add(scored.hash, scored.blueScore)
	}

	blocks := make([]scoredBlock, 0, len(found))
	for hash, blueScore := range found {
		blocks = append(blocks, scoredBlock{hash: &hash, blueScore: blueScore})
	}
	slices.SortFunc(blocks, func(a, b scoredBlock) int {
		return cmp.Or(cmp.Compare(a.blueScore, b.blueScore), cmp.Compare(a.hash.String(), b.hash.String()))
	})
	return blocks, nil
}

// blockHeap has the block with the highest blue score on top
type blockHeap []scoredBlock

func (h blockHeap) Len() int           { return len(h) }
func (h blockHeap) Less(i, j int) bool { return h[i].blueScore > h[j].blueScore }
func (h blockHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *blockHeap) Push(block any)    { *h = append(*h, block.(scoredBlock)) }
func (h *blockHeap) Pop() any {
	last := len(*h) - 1
	block := (*h)[last]
	*h = (*h)[:last]
	return block
}

// latestBlocks walks down from the tips, always on from the block with the highest blue score.
func latestBlocks(consensus externalapi.Consensus, limit int) ([]scoredBlock, error) {
	var waiting blockHeap
	seen := make(map[externalapi.DomainHash]struct{})
	push := func(hashes []*externalapi.DomainHash) error {
		for _, hash := range hashes {
			// The parent consensus gives genesis is no block.
			if _, ok := seen[*hash]; ok || hash.Equal(model.VirtualGenesisBlockHash) {
				continue
			}
			seen[*hash] = struct{}{}
			info, err := consensus.GetBlockInfo(hash)
			if err != nil {
				return err
			}
			if info.HasBody() {
				heap.Push(&waiting, scoredBlock{hash: hash, blueScore: info.BlueScore})
			}
		}
		return nil
	}
	tips, err := consensus.Tips()
	if err != nil {
		return nil, err
	}
	if err := push(tips); err != nil {
		return nil, err
	}
	blocks := make([]scoredBlock, 0, limit)
	for len(blocks) < limit && len(waiting) > 0 {
		block := heap.Pop(&waiting).(scoredBlock)
		blocks = append(blocks, block)
		parents, _, err := consensus.GetBlockRelations(block.hash)
		if err != nil {
			return nil, err
		}
		if err := push(parents); err != nil {
			return nil, err
		}
	}
	return blocks, nil
}

// rpcBlock returns a block like GetBlock does, and about how many bytes it takes. It is nil when the block was
// pruned meanwhile.
func rpcBlock(context *rpccontext.Context, hash *externalapi.DomainHash, includeTransactions bool) (*appmessage.RPCBlock, int, error) {
	block, found, err := context.Domain.Consensus().GetBlock(hash)
	if err != nil || !found {
		return nil, 0, err
	}
	shown := &externalapi.DomainBlock{Header: block.Header}
	size := 0
	if includeTransactions {
		shown = block
		for _, transaction := range block.Transactions {
			size += transactionSize(transaction)
		}
	}
	rpcBlock := appmessage.DomainBlockToRPCBlock(shown)
	err = context.PopulateRPCBlockWithVerboseData(rpcBlock, block.Header, block, includeTransactions)
	if errors.Is(err, rpccontext.ErrBuildBlockVerboseDataInvalidBlock) {
		return nil, 0, nil
	}
	return rpcBlock, size, err
}

// transactionSize is about how many bytes a transaction takes in an answer, where scripts are written in hex.
func transactionSize(transaction *externalapi.DomainTransaction) int {
	size := 300 + 2*len(transaction.Payload)
	for _, input := range transaction.Inputs {
		size += 200 + 2*len(input.SignatureScript)
	}
	for _, output := range transaction.Outputs {
		size += 150 + 2*len(output.ScriptPublicKey.Script)
	}
	return size
}
