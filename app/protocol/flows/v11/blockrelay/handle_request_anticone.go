package blockrelay

import (
	"container/heap"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/app/protocol/peer"
	"github.com/QuantumDAG/QDAG/v2/domain"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/config"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
)

// RequestAnticoneContext is the interface for the context needed for the HandleRequestHeaders flow.
type RequestAnticoneContext interface {
	Domain() domain.Domain
	Config() *config.Config
}

type handleRequestAnticoneFlow struct {
	RequestAnticoneContext
	incomingRoute, outgoingRoute *router.Route
	peer                         *peer.Peer
}

// HandleRequestAnticone handles RequestAnticone messages
func HandleRequestAnticone(context RequestAnticoneContext, incomingRoute *router.Route,
	outgoingRoute *router.Route, peer *peer.Peer,
) error {
	flow := &handleRequestAnticoneFlow{
		RequestAnticoneContext: context,
		incomingRoute:          incomingRoute,
		outgoingRoute:          outgoingRoute,
		peer:                   peer,
	}
	return flow.start()
}

func (flow *handleRequestAnticoneFlow) start() error {
	for {
		blockHash, contextHash, err := receiveRequestAnticone(flow.incomingRoute)
		if err != nil {
			return err
		}
		log.Debugf("Received requestAnticone with blockHash: %s, contextHash: %s", blockHash, contextHash)
		log.Debugf("Getting past(%s) cap anticone(%s) for peer %s", contextHash, blockHash, flow.peer)

		// GetAnticone is expected to be called by the syncee for getting the anticone of the header selected tip
		// intersected by past of relayed block, and is thus expected to be bounded by mergeset limit since
		// we relay blocks only if they enter virtual's mergeset. We add a 2 factor for possible sync gaps.
		var blockHashes []*externalapi.DomainHash
		blockHashes, err = flow.Domain().Consensus().GetAnticone(blockHash, contextHash, flow.Config().ActiveNetParams.MergeSetSizeLimit*5000)
		if err != nil {
			// GetAnticone fails, among other reasons, whenever blockHash or contextHash is a hash
			// this node does not have - a peer syncing from a point this node has pruned or never
			// had is a legitimate case, not evidence of anything attributable to the request.
			// Unconditionally banning here (as this used to) banned honest peers for that, and for
			// any of this node's own local errors underneath it. Returning the error unwrapped, like
			// the sibling GetHashesBetween/GetBlockHeaders calls in handle_request_headers.go
			// already do, lets flowcontext.HandleError's own classifier decide - it bans only for an
			// actual ruleerrors.RuleError, not for a not-found or an unexpected local failure.
			return err
		}
		log.Debugf("Got %d header hashes in past(%s) cap anticone(%s)", len(blockHashes), contextHash, blockHash)

		// Fetch headers in a single batch to reduce consensus read overhead
		domainHeaders, err := flow.Domain().Consensus().GetBlockHeaders(blockHashes)
		if err != nil {
			return err
		}
		// The peer inserts the headers in the order they arrive, so every header must follow its
		// parents in the batch.
		domainHeaders = sortHeadersTopologically(blockHashes, domainHeaders)
		blockHeaders := make([]*appmessage.MsgBlockHeader, len(domainHeaders))
		for i, dh := range domainHeaders {
			blockHeaders[i] = appmessage.DomainBlockHeaderToBlockHeader(dh)
		}

		blockHeadersMessage := appmessage.NewBlockHeadersMessage(blockHeaders)
		err = flow.outgoingRoute.Enqueue(blockHeadersMessage)
		if err != nil {
			return err
		}

		err = flow.outgoingRoute.Enqueue(appmessage.NewMsgDoneHeaders())
		if err != nil {
			return err
		}
	}
}

func receiveRequestAnticone(incomingRoute *router.Route) (blockHash *externalapi.DomainHash,
	contextHash *externalapi.DomainHash, err error,
) {
	message, err := incomingRoute.Dequeue()
	if err != nil {
		return nil, nil, err
	}
	msgRequestAnticone := message.(*appmessage.MsgRequestAnticone)

	return msgRequestAnticone.BlockHash, msgRequestAnticone.ContextHash, nil
}

// sortHeadersTopologically returns headers (hashes[i] is headers[i]'s hash) with every header after
// each of its direct parents in the batch. No header field is a topological key: DAGKnight chooses chain
// parents by rank, so a block's blue work or DAA score need not exceed a parent's it merges. Among the
// headers whose parents in the batch are all placed, the lowest DAA score goes first, then the smallest
// hash.
func sortHeadersTopologically(hashes []*externalapi.DomainHash, headers []externalapi.BlockHeader) []externalapi.BlockHeader {
	index := make(map[externalapi.DomainHash]int, len(hashes))
	for i, hash := range hashes {
		index[*hash] = i
	}
	pending := make([]int, len(headers))
	children := make([][]int, len(headers))
	for i, header := range headers {
		for _, parent := range header.DirectParents() {
			if p, inBatch := index[*parent]; inBatch && p != i {
				pending[i]++
				children[p] = append(children[p], i)
			}
		}
	}
	ready := &headerReadyHeap{hashes: hashes, headers: headers}
	for i := range headers {
		if pending[i] == 0 {
			ready.indexes = append(ready.indexes, i)
		}
	}
	heap.Init(ready)
	sorted := make([]externalapi.BlockHeader, 0, len(headers))
	for ready.Len() > 0 {
		next := heap.Pop(ready).(int)
		sorted = append(sorted, headers[next])
		for _, child := range children[next] {
			pending[child]--
			if pending[child] == 0 {
				heap.Push(ready, child)
			}
		}
	}
	return sorted
}

type headerReadyHeap struct {
	hashes  []*externalapi.DomainHash
	headers []externalapi.BlockHeader
	indexes []int
}

func (h *headerReadyHeap) Len() int { return len(h.indexes) }
func (h *headerReadyHeap) Less(i, j int) bool {
	a, b := h.indexes[i], h.indexes[j]
	if da, db := h.headers[a].DAAScore(), h.headers[b].DAAScore(); da != db {
		return da < db
	}
	return h.hashes[a].Less(h.hashes[b])
}
func (h *headerReadyHeap) Swap(i, j int) { h.indexes[i], h.indexes[j] = h.indexes[j], h.indexes[i] }
func (h *headerReadyHeap) Push(x any)    { h.indexes = append(h.indexes, x.(int)) }
func (h *headerReadyHeap) Pop() any {
	last := h.indexes[len(h.indexes)-1]
	h.indexes = h.indexes[:len(h.indexes)-1]
	return last
}
