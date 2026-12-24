package explorer

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
	"github.com/pkg/errors"
)

const (
	// tipCacheSize bounds the blocks that are kept until the chain merges them. A block is merged within seconds;
	// what stays longer is not going to be merged.
	tipCacheSize = 2000
	// announcedQueueSize bounds the announced blocks that wait to be fetched. When it is full the oldest is left out
	// of the live view; the index gets it anyway.
	announcedQueueSize = 500
	eventQueueSize     = 200
	blockFetchers      = 3
	recentBlocks       = 10
)

// fullBlock is a block with its transactions.
type fullBlock struct {
	hash         Hash
	record       *BlockRecord
	transactions []*signedTransaction
	receivedAt   time.Time
}

// tipCache holds the blocks the node has announced and the chain has not merged yet.
type tipCache struct {
	mutex        sync.RWMutex
	blocks       map[Hash]*fullBlock
	order        []Hash // oldest first; may name blocks that are gone
	transactions map[Hash][]Hash
}

func newTipCache() *tipCache {
	return &tipCache{blocks: make(map[Hash]*fullBlock), transactions: make(map[Hash][]Hash)}
}

func (c *tipCache) add(block *fullBlock) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if _, ok := c.blocks[block.hash]; ok {
		return
	}
	c.blocks[block.hash] = block
	c.order = append(c.order, block.hash)
	for _, id := range block.record.TransactionIDs {
		c.transactions[id] = append(c.transactions[id], block.hash)
	}
	for len(c.order) > tipCacheSize {
		c.remove(c.order[0])
		c.order = c.order[1:]
	}
}

func (c *tipCache) remove(hash Hash) {
	block, ok := c.blocks[hash]
	if !ok {
		return
	}
	delete(c.blocks, hash)
	for _, id := range block.record.TransactionIDs {
		blocks := c.transactions[id][:0]
		for _, other := range c.transactions[id] {
			if other != hash {
				blocks = append(blocks, other)
			}
		}
		if len(blocks) == 0 {
			delete(c.transactions, id)
		} else {
			c.transactions[id] = blocks
		}
	}
}

// merged forgets the blocks that are in the index now.
func (c *tipCache) merged(change *ChainChange) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	for _, added := range change.Added {
		for _, block := range added.Merged {
			c.remove(block.Hash)
		}
	}
	order := c.order[:0]
	for _, hash := range c.order {
		if _, ok := c.blocks[hash]; ok {
			order = append(order, hash)
		}
	}
	c.order = order
}

func (c *tipCache) block(hash Hash) *fullBlock {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	return c.blocks[hash]
}

// newest returns up to limit blocks, the latest received first.
func (c *tipCache) newest(limit int) []*fullBlock {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	var blocks []*fullBlock
	for i := len(c.order) - 1; i >= 0 && len(blocks) < limit; i-- {
		if block, ok := c.blocks[c.order[i]]; ok {
			blocks = append(blocks, block)
		}
	}
	return blocks
}

// transaction returns a transaction of a block that is not merged yet, or nil.
func (c *tipCache) transaction(id Hash) *Transaction {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	var transaction *Transaction
	for _, hash := range c.transactions[id] {
		block := c.blocks[hash]
		for i, other := range block.record.TransactionIDs {
			if other != id || i >= len(block.transactions) {
				continue
			}
			if transaction == nil {
				transaction = &Transaction{ID: id, Body: block.transactions[i]}
			}
			transaction.Blocks = append(transaction.Blocks, TransactionBlock{
				Hash: hash, Time: block.record.Header.TimeInMilliseconds(), BlueScore: block.record.Header.BlueScore(),
			})
		}
	}
	return transaction
}

// Event is something that just happened, as JSON.
type Event struct {
	Name string
	Data json.RawMessage
}

// hub hands events to everybody who listens.
type hub struct {
	mutex     sync.Mutex
	listeners map[chan Event]struct{}
}

func newHub() *hub { return &hub{listeners: make(map[chan Event]struct{})} }

// listen returns a channel of events, which is closed for a listener that does not keep up, and a function that ends
// listening.
func (h *hub) listen() (<-chan Event, func()) {
	listener := make(chan Event, eventQueueSize)
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.listeners[listener] = struct{}{}
	return listener, func() {
		h.mutex.Lock()
		defer h.mutex.Unlock()
		h.drop(listener)
	}
}

func (h *hub) drop(listener chan Event) {
	if _, ok := h.listeners[listener]; ok {
		delete(h.listeners, listener)
		close(listener)
	}
}

func (h *hub) publish(name string, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		log.Errorf("Cannot publish %s: %s", name, err)
		return
	}
	h.mutex.Lock()
	defer h.mutex.Unlock()
	for listener := range h.listeners {
		select {
		case listener <- Event{Name: name, Data: data}:
		default:
			h.drop(listener)
		}
	}
}

func (h *hub) count() int {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return len(h.listeners)
}

// fullBlockOf turns a block of the node's RPC into one like those of the index.
func fullBlockOf(rpcBlock *appmessage.RPCBlock) (*fullBlock, error) {
	if rpcBlock == nil || rpcBlock.Header == nil || rpcBlock.VerboseData == nil {
		return nil, errors.New("the node sent no block")
	}
	// A proof-of-work hash is asked for here so that it is not computed, which takes milliseconds.
	block, err := appmessage.RPCBlockToDomainBlock(rpcBlock, "not computed")
	if err != nil {
		return nil, err
	}
	verbose := rpcBlock.VerboseData
	record := &BlockRecord{Header: block.Header}
	if verbose.SelectedParentHash != "" {
		if record.SelectedParent, err = ParseHash(verbose.SelectedParentHash); err != nil {
			return nil, err
		}
	}
	for _, list := range []struct {
		from []string
		to   *[]Hash
	}{
		{verbose.MergeSetBluesHashes, &record.MergeSetBlues},
		{verbose.MergeSetRedsHashes, &record.MergeSetReds},
	} {
		for _, s := range list.from {
			hash, err := ParseHash(s)
			if err != nil {
				return nil, err
			}
			*list.to = append(*list.to, hash)
		}
	}
	transactions := make([]*signedTransaction, len(block.Transactions))
	for i, transaction := range block.Transactions {
		transactions[i] = &signedTransaction{DomainTransaction: transaction}
		record.TransactionIDs = append(record.TransactionIDs, txIDOf(consensushashing.TransactionID(transaction)))
	}
	return &fullBlock{
		hash: hashOf(consensushashing.HeaderHash(block.Header)), record: record, transactions: transactions,
		receivedAt: time.Now(),
	}, nil
}

// blockFromNode returns nil for a block the node does not have.
func blockFromNode(ctx context.Context, node *nodePool, hash Hash) (*fullBlock, error) {
	response, err := nodeCall(ctx, node, func(client *rpcclient.RPCClient) (*appmessage.GetBlockResponseMessage, error) {
		return client.GetBlock(hash.String(), true)
	})
	if errors.Is(err, ErrNodeUnavailable) {
		return nil, err
	}
	if err != nil || response.Block == nil || len(response.Block.Transactions) == 0 {
		return nil, nil
	}
	return fullBlockOf(response.Block)
}

// watchBlocks calls onBlock with every block the node adds and for which onAnnounced returns true, until ctx is done.
func watchBlocks(ctx context.Context, node *nodePool, onAnnounced func() bool, onBlock func(*fullBlock)) {
	announced := make(chan Hash, announcedQueueSize)
	for range blockFetchers {
		spawn("watchBlocks.fetch", func() {
			for {
				select {
				case <-ctx.Done():
					return
				case hash := <-announced:
					block, err := blockFromNode(ctx, node, hash)
					if err != nil || block == nil {
						log.Debugf("Could not fetch the new block %s: %v", hash, err)
						continue
					}
					onBlock(block)
				}
			}
		})
	}

	var client *rpcclient.RPCClient
	for {
		var err error
		client, err = rpcclient.NewRPCClient(node.address)
		if err == nil {
			client.SetTimeout(nodeCallTimeout)
			err = client.RegisterForBlockAddedNotifications(func(notification *appmessage.BlockAddedNotificationMessage) {
				if !onAnnounced() {
					return
				}
				hash, err := ParseHash(notification.Block.VerboseData.Hash)
				if err != nil {
					return
				}
				for {
					select {
					case announced <- hash:
						return
					default:
					}
					select {
					case <-announced:
					default:
					}
				}
			})
			if err == nil {
				break // It registers again by itself when it lost the connection
			}
			_ = client.Close()
		}
		log.Debugf("Cannot listen for new blocks yet: %s", err)
		sleep(ctx, retryDelay)
		if ctx.Err() != nil {
			return
		}
	}
	<-ctx.Done()
	_ = client.Close()
}
