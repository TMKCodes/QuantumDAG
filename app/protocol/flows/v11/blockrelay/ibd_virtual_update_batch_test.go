package blockrelay

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/config"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/netadapter/router"
)

type ibdVirtualBatchConsensus struct {
	externalapi.Consensus

	blocks                []*externalapi.DomainBlock
	headers               map[externalapi.DomainHash]externalapi.BlockHeader
	nearlySyncedResults   []bool
	nearlySyncedCallCount int
	updateVirtualValues   []bool
	resolveVirtualCalls   int
}

func (c *ibdVirtualBatchConsensus) GetMissingBlockBodyHashes(_ *externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	hashes := make([]*externalapi.DomainHash, len(c.blocks))
	for i, block := range c.blocks {
		hashes[i] = consensushashing.BlockHash(block)
	}
	return hashes, nil
}

func (c *ibdVirtualBatchConsensus) GetBlockHeader(hash *externalapi.DomainHash) (externalapi.BlockHeader, error) {
	header, ok := c.headers[*hash]
	if !ok {
		return nil, fmt.Errorf("unknown block header %s", hash)
	}
	return header, nil
}

func (c *ibdVirtualBatchConsensus) IsNearlySynced() (bool, error) {
	resultIndex := c.nearlySyncedCallCount
	c.nearlySyncedCallCount++
	if resultIndex >= len(c.nearlySyncedResults) {
		return c.nearlySyncedResults[len(c.nearlySyncedResults)-1], nil
	}
	return c.nearlySyncedResults[resultIndex], nil
}

func (c *ibdVirtualBatchConsensus) ValidateAndInsertBlock(_ *externalapi.DomainBlock, updateVirtual bool,
	_ bool,
) error {
	c.updateVirtualValues = append(c.updateVirtualValues, updateVirtual)
	return nil
}

func (c *ibdVirtualBatchConsensus) ResolveVirtual(_ func(uint64, uint64)) error {
	c.resolveVirtualCalls++
	return nil
}

type ibdVirtualBatchDomain struct {
	domain.Domain
	consensus externalapi.Consensus
}

func (d *ibdVirtualBatchDomain) Consensus() externalapi.Consensus { return d.consensus }

type ibdVirtualBatchContext struct {
	IBDContext
	domain domain.Domain
	config *config.Config
}

func (c *ibdVirtualBatchContext) Domain() domain.Domain                     { return c.domain }
func (c *ibdVirtualBatchContext) Config() *config.Config                    { return c.config }
func (c *ibdVirtualBatchContext) OnNewBlock(*externalapi.DomainBlock) error { return nil }
func (c *ibdVirtualBatchContext) OnNewBlockTemplate() error                 { return nil }
func (c *ibdVirtualBatchContext) UpdatePruningPointIfRequired()             {}

func TestSyncMissingBlockBodiesBatchesVirtualUpdatesWhenNearlySynced(t *testing.T) {
	testCases := []struct {
		name                string
		nearlySyncedResults []bool
		expectedResolves    int
		expectedChecks      int
	}{
		{
			name:                "near tip resolves each bounded group",
			nearlySyncedResults: []bool{true, false},
			expectedResolves:    2,
			expectedChecks:      2,
		},
		{
			name:                "far behind resolves once at the end",
			nearlySyncedResults: []bool{false},
			expectedResolves:    1,
			expectedChecks:      1,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			blocks := make([]*externalapi.DomainBlock, ibdVirtualUpdateBatchSize+2)
			headers := make(map[externalapi.DomainHash]externalapi.BlockHeader, len(blocks))
			hashes := make(map[externalapi.DomainHash]*externalapi.DomainBlock, len(blocks))
			for i := range blocks {
				block := dagconfig.MainnetParams.GenesisBlock.Clone()
				mutableHeader := block.Header.ToMutable()
				mutableHeader.SetNonce(block.Header.Nonce() + uint64(i+1))
				block.Header = mutableHeader.ToImmutable()
				blocks[i] = block
				hash := consensushashing.BlockHash(block)
				headers[*hash] = block.Header
				hashes[*hash] = block
			}

			consensus := &ibdVirtualBatchConsensus{
				blocks:              blocks,
				headers:             headers,
				nearlySyncedResults: testCase.nearlySyncedResults,
			}
			context := &ibdVirtualBatchContext{
				domain: &ibdVirtualBatchDomain{consensus: consensus},
				config: &config.Config{Flags: &config.Flags{IBDDequeueTimeout: time.Second}},
			}
			flow := &handleIBDFlow{
				IBDContext:        context,
				incomingRoute:     router.NewRoute("incoming"),
				outgoingRoute:     router.NewRoute("outgoing"),
				lastRateCheckTime: time.Now(),
			}

			responseDone := make(chan error, 1)
			go func() {
				message, err := flow.outgoingRoute.DequeueWithTimeout(time.Second)
				if err != nil {
					responseDone <- err
					return
				}
				request, ok := message.(*appmessage.MsgRequestIBDBlocks)
				if !ok {
					responseDone <- fmt.Errorf("got %T, want MsgRequestIBDBlocks", message)
					return
				}
				for _, hash := range request.Hashes {
					block := hashes[*hash]
					if block == nil {
						responseDone <- fmt.Errorf("no test block for requested hash %s", hash)
						return
					}
					if err := flow.incomingRoute.Enqueue(
						appmessage.NewMsgIBDBlock(appmessage.DomainBlockToMsgBlock(block))); err != nil {
						responseDone <- err
						return
					}
				}
				responseDone <- nil
			}()

			highHash := consensushashing.BlockHash(blocks[len(blocks)-1])
			if err := flow.syncMissingBlockBodies(highHash); err != nil {
				t.Fatalf("syncMissingBlockBodies: %+v", err)
			}
			if err := <-responseDone; err != nil {
				t.Fatalf("responding to IBD request: %+v", err)
			}

			if consensus.resolveVirtualCalls != testCase.expectedResolves {
				t.Fatalf("ResolveVirtual called %d times, want %d", consensus.resolveVirtualCalls,
					testCase.expectedResolves)
			}
			if consensus.nearlySyncedCallCount != testCase.expectedChecks {
				t.Fatalf("IsNearlySynced called %d times, want %d", consensus.nearlySyncedCallCount,
					testCase.expectedChecks)
			}
			if len(consensus.updateVirtualValues) != len(blocks) {
				t.Fatalf("ValidateAndInsertBlock called %d times, want %d", len(consensus.updateVirtualValues),
					len(blocks))
			}
			for i, updateVirtual := range consensus.updateVirtualValues {
				if updateVirtual {
					t.Fatalf("block %d updated virtual inline; IBD should resolve only at batch boundaries", i)
				}
			}
		})
	}
}
