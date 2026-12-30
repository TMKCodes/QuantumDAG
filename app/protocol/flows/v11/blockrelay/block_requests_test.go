package blockrelay

import (
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	peerpkg "github.com/QuantumDAG/QDAG/v2/app/protocol/peer"
	"github.com/QuantumDAG/QDAG/v2/domain"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
)

type prefetchConsensus struct{ externalapi.Consensus }

func (prefetchConsensus) HasBlock(*externalapi.DomainHash) (bool, error) { return false, nil }

func (prefetchConsensus) GetBlock(*externalapi.DomainHash) (*externalapi.DomainBlock, bool, error) {
	return dagconfig.MainnetParams.GenesisBlock, true, nil
}

type prefetchDomain struct{ domain.Domain }

func (prefetchDomain) Consensus() externalapi.Consensus { return prefetchConsensus{} }

type prefetchContext struct{ requestedBlocksContext }

func (prefetchContext) Domain() domain.Domain { return prefetchDomain{} }
func (prefetchContext) IsIBDRunning() bool    { return false }

func newPrefetchTestFlow() *handleRelayInvsFlow {
	flow := newRelayInvsReaderTestFlow()
	flow.RelayInvsContext = prefetchContext{flow.RelayInvsContext.(requestedBlocksContext)}
	return flow
}

// TestRelayInvsRequestsBlocksAhead: the incoming reader requests announced blocks while the flow is busy, up to
// maxPrefetchedBlocks, and the flow requests the rest as it finishes with earlier ones.
func TestRelayInvsRequestsBlocksAhead(t *testing.T) {
	flow := newPrefetchTestFlow()
	flow.startIncomingReader()
	const announced = maxPrefetchedBlocks + 5
	for i := range announced {
		if err := flow.incomingRoute.Enqueue(appmessage.NewMsgInvBlock(backlogTestInv(i, false).Hash)); err != nil {
			t.Fatalf("Enqueue: %+v", err)
		}
	}
	for deadline := time.Now().Add(5 * time.Second); len(flow.invChan) < announced; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the reader passed on %d of %d invs", len(flow.invChan), announced)
		}
	}
	if sent := flow.outgoingRoute.Length(); sent != maxPrefetchedBlocks {
		t.Fatalf("%d blocks were requested ahead, want %d", sent, maxPrefetchedBlocks)
	}

	inv, err := flow.readInv()
	if err != nil {
		t.Fatalf("readInv: %+v", err)
	}
	if inv.request == nil || !flow.requests.receive(inv.Hash, dagconfig.MainnetParams.GenesisBlock) {
		t.Fatalf("the first announced block was not requested")
	}
	if _, err := flow.awaitBlock(inv.request); err != nil {
		t.Fatalf("awaitBlock: %+v", err)
	}
	flow.requests.release(inv.request)
	flow.prefetchQueuedBlocks()
	if sent := flow.outgoingRoute.Length(); sent != maxPrefetchedBlocks+1 {
		t.Fatalf("%d requests after the flow finished with a block, want %d", sent, maxPrefetchedBlocks+1)
	}

	// Blocks this flow requested and gives up are free for other peers.
	flow.incomingRoute.Close()
	<-flow.incomingDone
	flow.requests.close()
	for i := range announced {
		if flow.SharedRequestedBlocks().AddIfNotExists(backlogTestInv(i, false).Hash) {
			t.Fatalf("block %d is still marked as requested after the flow ended", i)
		}
	}
}

// TestSkipStaleInvsReleasesRequests: a block requested ahead whose inv is skipped can be requested from other
// peers, is accepted when it arrives, once, and is not requested twice from this peer while it is on its way.
func TestSkipStaleInvsReleasesRequests(t *testing.T) {
	flow := newPrefetchTestFlow()
	invs := []invRelayBlock{backlogTestInv(0, false), backlogTestInv(1, false), backlogTestInv(2, false)}
	for i := range invs {
		flow.prefetchBlock(&invs[i])
	}
	flow.invsQueue = append(flow.invsQueue, invs[1])
	flow.invChan <- invs[2]
	if newest := flow.skipStaleInvs(invs[0], 1); newest.request != invs[2].request || newest.request == nil {
		t.Fatalf("the newest inv lost its request")
	}

	shared := flow.SharedRequestedBlocks()
	for i, wantRequested := range []bool{false, false, true} {
		if requested := shared.AddIfNotExists(invs[i].Hash); requested != wantRequested {
			t.Fatalf("block %d marked as requested: %t, want %t", i, requested, wantRequested)
		}
	}
	shared.Remove(invs[0].Hash)
	shared.Remove(invs[1].Hash)

	block := dagconfig.MainnetParams.GenesisBlock
	if !flow.requests.receive(invs[0].Hash, block) || flow.requests.receive(invs[0].Hash, block) {
		t.Fatalf("a skipped block must be accepted exactly once")
	}

	again := backlogTestInv(1, false)
	flow.prefetchBlock(&again)
	if again.request == nil || flow.outgoingRoute.Length() != len(invs) {
		t.Fatalf("block 1, announced again while on its way, has request %v and %d requests were sent, want %d",
			again.request, flow.outgoingRoute.Length(), len(invs))
	}
}

type servingContext struct{}

func (servingContext) Domain() domain.Domain { return prefetchDomain{} }

// TestRelayBlockRequestsAreNotRateLimited: requests used to be answered at four times the number of CPUs per
// second, which on a machine with two CPUs is slower than the network makes blocks.
func TestRelayBlockRequestsAreNotRateLimited(t *testing.T) {
	incomingRoute, outgoingRoute := router.NewRoute("incoming"), router.NewRoute("outgoing")
	const requests = 1000
	for range requests {
		if err := incomingRoute.Enqueue(appmessage.NewMsgRequestRelayBlocks([]*externalapi.DomainHash{{}})); err != nil {
			t.Fatalf("Enqueue: %+v", err)
		}
	}
	done := make(chan error, 1)
	go func() {
		done <- HandleRelayBlockRequests(servingContext{}, incomingRoute, outgoingRoute, peerpkg.New(loopbackNetConnection(t)))
	}()
	timeout := 2 * time.Second
	for deadline := time.Now().Add(timeout); outgoingRoute.Length() < requests; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("answered %d of %d requests in %s", outgoingRoute.Length(), requests, timeout)
		}
	}
	incomingRoute.Close()
	<-done
}
