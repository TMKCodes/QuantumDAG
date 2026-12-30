package blockrelay

import (
	"sync"

	"github.com/QuantumDAG/QDAG/v2/app/protocol/flowcontext"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// maxPrefetchedBlocks is the number of blocks one peer may have been asked for that the relay flow has not
// finished with. It has to cover the blocks made during a round trip plus the time the flow spends on a block:
// 32 is 3.2 seconds of blocks at 10 blocks per second. It also bounds the blocks held in memory for a peer.
const maxPrefetchedBlocks = 32

// blockRequest is a block the peer was asked for with RequestRelayBlocks.
type blockRequest struct {
	hash *externalapi.DomainHash
	// block delivers the block. It has room for the one block, so delivering it never waits for the flow.
	block chan *externalapi.DomainBlock

	// held is set while the flow still wants the block. The hash is in SharedRequestedBlocks meanwhile, so
	// no other peer is asked for it.
	held     bool
	received bool
}

// blockRequests holds the requests to one peer that are unanswered or whose block the flow has not finished with.
// The incoming reader and the relay flow both use it.
type blockRequests struct {
	lock     sync.Mutex
	shared   *flowcontext.SharedRequestedBlocks
	requests map[externalapi.DomainHash]*blockRequest
	closed   bool
}

func newBlockRequests(shared *flowcontext.SharedRequestedBlocks) *blockRequests {
	return &blockRequests{
		shared:   shared,
		requests: make(map[externalapi.DomainHash]*blockRequest),
	}
}

// open calls send to request the block, unless it is requested already - from this peer or another - or the
// limit of open requests is reached (0 is no limit). It returns nil when it opened no request. The caller must
// release the request it gets.
func (r *blockRequests) open(hash *externalapi.DomainHash, limit int, send func() error) (*blockRequest, error) {
	r.lock.Lock()
	defer r.lock.Unlock()

	request, unanswered := r.requests[*hash]
	if r.closed || (unanswered && request.held) || (!unanswered && limit > 0 && len(r.requests) >= limit) {
		return nil, nil
	}
	if r.shared.AddIfNotExists(hash) {
		return nil, nil
	}
	if unanswered {
		// The flow dropped the announcement after the block was requested, and the block is still on its way.
		request.held = true
		return request, nil
	}
	err := send()
	if err != nil {
		r.shared.Remove(hash)
		return nil, err
	}
	request = &blockRequest{hash: hash, block: make(chan *externalapi.DomainBlock, 1), held: true}
	r.requests[*hash] = request
	return request, nil
}

// receive hands a block from the peer to its request. It returns false if there is none waiting for it.
func (r *blockRequests) receive(hash *externalapi.DomainHash, block *externalapi.DomainBlock) bool {
	r.lock.Lock()
	defer r.lock.Unlock()

	request, ok := r.requests[*hash]
	if !ok || request.received {
		return false
	}
	request.received = true
	if request.held {
		request.block <- block
	} else {
		delete(r.requests, *hash)
	}
	return true
}

// release ends the flow's interest in the block, so other peers can be asked for it. An unanswered request is
// remembered, because its block will still arrive. A nil request is ignored.
func (r *blockRequests) release(request *blockRequest) {
	if request == nil {
		return
	}
	r.lock.Lock()
	defer r.lock.Unlock()

	if !request.held {
		return
	}
	request.held = false
	r.shared.Remove(request.hash)
	if request.received {
		delete(r.requests, *request.hash)
	}
}

// close releases every request and refuses new ones.
func (r *blockRequests) close() {
	r.lock.Lock()
	defer r.lock.Unlock()

	r.closed = true
	for _, request := range r.requests {
		if request.held {
			request.held = false
			r.shared.Remove(request.hash)
		}
	}
	clear(r.requests)
}
