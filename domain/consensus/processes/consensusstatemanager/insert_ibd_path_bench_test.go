package consensusstatemanager_test

import (
	"fmt"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
)

// BenchmarkInsertBlocksIBDPath compares the relay path (header and body together) with the nearly-synced IBD path
// (every header first, without updating virtual, then every body updating virtual) over the same blocks. ibd-on-top
// updates virtual only for a body on top of its selected parent, as nearly-synced IBD does.
func BenchmarkInsertBlocksIBDPath(b *testing.B) {
	setup, timed := mineInsertThroughputBlocks(b, 132, 60, 3)
	for _, mode := range []string{"relay", "ibd", "ibd-on-top", "ibd-resolve-once"} {
		ibd := mode != "relay"
		resolveOnce := mode == "ibd-resolve-once"
		name := mode
		b.Run(name, func(b *testing.B) {
			var headers, bodies float64
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				peer, teardown := newInsertThroughputConsensus(b, fmt.Sprintf("peer%d", i))
				for _, block := range setup {
					if err := peer.ValidateAndInsertBlock(block.Clone(), true, true); err != nil {
						b.Fatalf("setup block: %+v", err)
					}
				}
				b.StartTimer()
				if ibd {
					start := b.Elapsed()
					for _, block := range timed {
						header := &externalapi.DomainBlock{Header: block.Header}
						if err := peer.ValidateAndInsertBlock(header, false, true); err != nil {
							b.Fatalf("header: %+v", err)
						}
					}
					headers += (b.Elapsed() - start).Seconds()
				}
				start := b.Elapsed()
				for _, block := range timed {
					updateVirtual := !resolveOnce
					if mode == "ibd-on-top" {
						var err error
						updateVirtual, err = peer.IsVirtualSelectedParentInPastOf(consensushashing.BlockHash(block))
						if err != nil {
							b.Fatalf("IsVirtualSelectedParentInPastOf: %+v", err)
						}
					}
					if err := peer.ValidateAndInsertBlock(block.Clone(), updateVirtual, true); err != nil {
						b.Fatalf("block: %+v", err)
					}
				}
				if resolveOnce || mode == "ibd-on-top" {
					if err := peer.ResolveVirtual(nil); err != nil {
						b.Fatalf("ResolveVirtual: %+v", err)
					}
				}
				bodies += (b.Elapsed() - start).Seconds()
				b.StopTimer()
				teardown(false)
			}
			b.ReportMetric(headers*1000/float64(b.N*len(timed)), "header-ms/block")
			b.ReportMetric(bodies*1000/float64(b.N*len(timed)), "body-ms/block")
		})
	}
}
