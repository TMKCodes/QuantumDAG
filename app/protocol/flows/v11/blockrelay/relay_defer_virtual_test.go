package blockrelay

import (
	"math/big"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
)

// deferringConsensus records how blocks are inserted and when virtual is resolved.
type deferringConsensus struct {
	externalapi.Consensus
	updateVirtualArgs []bool
	resolves          int
	virtualParents    []*externalapi.DomainHash
	parentsAfter      []*externalapi.DomainHash
}

func (c *deferringConsensus) ValidateAndInsertBlock(_ *externalapi.DomainBlock, updateVirtual bool, _ bool) error {
	c.updateVirtualArgs = append(c.updateVirtualArgs, updateVirtual)
	return nil
}

func (c *deferringConsensus) ResolveVirtual(func(uint64, uint64)) error {
	c.resolves++
	c.virtualParents = c.parentsAfter
	return nil
}

func (c *deferringConsensus) GetVirtualInfo() (*externalapi.VirtualInfo, error) {
	return &externalapi.VirtualInfo{ParentHashes: c.virtualParents}, nil
}

// GetBlock answers with a block without a PoW hash, which relayBlock does not announce.
func (c *deferringConsensus) GetBlock(*externalapi.DomainHash) (*externalapi.DomainBlock, bool, error) {
	header := blockheader.NewImmutableBlockHeader(constants.BlockVersion, nil, &externalapi.DomainHash{},
		&externalapi.DomainHash{}, &externalapi.DomainHash{}, 0, 0, 1, 0, 0, big.NewInt(0), &externalapi.DomainHash{})
	return &externalapi.DomainBlock{Header: header}, true, nil
}

type deferringDomain struct {
	domain.Domain
	consensus *deferringConsensus
}

func (d deferringDomain) Consensus() externalapi.Consensus { return d.consensus }

type deferringContext struct {
	RelayInvsContext
	dom               deferringDomain
	newBlockTemplates int
}

func (c *deferringContext) Domain() domain.Domain { return c.dom }
func (c *deferringContext) OnNewBlockTemplate() error {
	c.newBlockTemplates++
	return nil
}

func newDeferringFlow() (*handleRelayInvsFlow, *deferringContext) {
	hash := func(b byte) *externalapi.DomainHash {
		return externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{b})
	}
	ctx := &deferringContext{dom: deferringDomain{consensus: &deferringConsensus{
		virtualParents: []*externalapi.DomainHash{hash(1)},
		parentsAfter:   []*externalapi.DomainHash{hash(2)},
	}}}
	flow := &handleRelayInvsFlow{
		RelayInvsContext: ctx,
		invChan:          make(chan invRelayBlock, maxDeferredVirtualUpdates+2),
	}
	return flow, ctx
}

// TestRelayDefersVirtualWhileInvsAreQueued pins that a relayed block is inserted without updating virtual while
// more invs wait behind it, that the block that empties the queue updates virtual, and that no more than
// maxDeferredVirtualUpdates blocks in a row are inserted without it. Updating virtual per block made a node that
// had fallen behind a competing branch spend 640 ms on each of its blocks, so it never caught up.
func TestRelayDefersVirtualWhileInvsAreQueued(t *testing.T) {
	flow, ctx := newDeferringFlow()
	consensus := ctx.dom.consensus
	block := &externalapi.DomainBlock{}

	// Two invs are queued behind the first block: the first two blocks defer, the third updates virtual.
	flow.invChan <- invRelayBlock{}
	flow.invChan <- invRelayBlock{}
	for i := 0; i < 3; i++ {
		if i > 0 {
			<-flow.invChan
		}
		err := flow.processBlock(nil, block, false)
		if err != nil {
			t.Fatalf("processBlock: %+v", err)
		}
	}
	want := []bool{false, false, true}
	for i, got := range consensus.updateVirtualArgs {
		if got != want[i] {
			t.Fatalf("block %d inserted with updateVirtual=%t, want %t (all: %v)", i, got, want[i],
				consensus.updateVirtualArgs)
		}
	}
	if flow.deferredVirtualUpdates != 0 {
		t.Fatalf("%d deferred updates left after the queue emptied, want 0", flow.deferredVirtualUpdates)
	}

	// With invs always queued, the block after maxDeferredVirtualUpdates deferred ones updates virtual.
	consensus.updateVirtualArgs = nil
	flow.invChan <- invRelayBlock{}
	for i := 0; i <= maxDeferredVirtualUpdates; i++ {
		err := flow.processBlock(nil, block, false)
		if err != nil {
			t.Fatalf("processBlock: %+v", err)
		}
	}
	for i, got := range consensus.updateVirtualArgs {
		if want := i == maxDeferredVirtualUpdates; got != want {
			t.Fatalf("block %d of a long backlog inserted with updateVirtual=%t, want %t", i, got, want)
		}
	}
}

// TestRelayResolvesDeferredVirtualWhenTheQueueEmpties pins that blocks inserted without virtual do not leave it
// unresolved when the invs that held it back were all skipped: once nothing is queued, the flow resolves virtual
// and raises the new block template event for its new parents.
func TestRelayResolvesDeferredVirtualWhenTheQueueEmpties(t *testing.T) {
	flow, ctx := newDeferringFlow()
	consensus := ctx.dom.consensus

	flow.invChan <- invRelayBlock{}
	err := flow.processBlock(nil, &externalapi.DomainBlock{}, false)
	if err != nil {
		t.Fatalf("processBlock: %+v", err)
	}
	<-flow.invChan // the queued inv was for a block this node already had
	if flow.deferredVirtualUpdates != 1 {
		t.Fatalf("%d deferred updates, want 1", flow.deferredVirtualUpdates)
	}

	err = flow.resolveDeferredVirtual()
	if err != nil {
		t.Fatalf("resolveDeferredVirtual: %+v", err)
	}
	if consensus.resolves != 1 {
		t.Fatalf("virtual resolved %d times, want 1", consensus.resolves)
	}
	if flow.deferredVirtualUpdates != 0 {
		t.Fatalf("%d deferred updates left after resolving, want 0", flow.deferredVirtualUpdates)
	}
	if ctx.newBlockTemplates != 1 {
		t.Fatalf("new block template event raised %d times for virtual's new parents, want 1", ctx.newBlockTemplates)
	}
}
