package explorer

import (
	"context"
	"time"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
	"github.com/pkg/errors"
)

const (
	nodeCallTimeout = 20 * time.Second
	// indexerCallTimeout is longer: an answer can be many megabytes, and nobody is waiting for a page.
	indexerCallTimeout = 2 * time.Minute
)

// ErrNodeUnavailable is returned for a call the node did not answer.
var ErrNodeUnavailable = errors.New("the node does not answer")

// nodePool makes calls to the node over a few connections. The node's client matches an answer to its question by
// type alone, so two calls of one kind must never share a connection at the same time.
type nodePool struct {
	address string
	timeout time.Duration
	// clients holds one entry per connection that is free; nil for one that is not open yet.
	clients chan *rpcclient.RPCClient
}

func newNodePool(address string, connections int, timeout time.Duration) *nodePool {
	pool := &nodePool{address: address, timeout: timeout, clients: make(chan *rpcclient.RPCClient, connections)}
	for range connections {
		pool.clients <- nil
	}
	return pool
}

// close waits for the calls that are running.
func (p *nodePool) close() {
	for range cap(p.clients) {
		if client := <-p.clients; client != nil {
			_ = client.Close()
		}
	}
}

// nodeCall runs call on a free connection.
func nodeCall[T any](ctx context.Context, p *nodePool, call func(*rpcclient.RPCClient) (T, error)) (T, error) {
	var nothing T
	var client *rpcclient.RPCClient
	select {
	case client = <-p.clients:
	case <-ctx.Done():
		return nothing, errors.Wrap(ErrNodeUnavailable, "every connection is busy")
	}
	defer func() { p.clients <- client }()

	if client == nil {
		var err error
		client, err = rpcclient.NewRPCClient(p.address)
		if err != nil {
			client = nil
			return nothing, errors.Wrap(ErrNodeUnavailable, err.Error())
		}
		client.SetTimeout(p.timeout)
	}
	answer, err := call(client)
	if errors.Is(err, router.ErrTimeout) || errors.Is(err, router.ErrRouteClosed) {
		// The late answer to this call would be taken for the answer to the next one.
		broken := client
		client = nil
		spawn("nodeCall-close", func() { _ = broken.Close() })
		return nothing, errors.Wrap(ErrNodeUnavailable, err.Error())
	}
	return answer, err
}
