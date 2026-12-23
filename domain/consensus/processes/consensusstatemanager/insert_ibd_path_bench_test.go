package consensusstatemanager_test

import (
	"fmt"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// BenchmarkInsertBlocksIBDPath compares the relay path (header and body together) with the nearly-synced IBD path
// (every header first, then every body, neither updating virtual, which is resolved at the end of the batch) over the
// same blocks. ibd-update-each updates virtual for every body instead.
func BenchmarkInsertBlocksIBDPath(b *testing.B) {
	setup, timed := mineInsertThroughputBlocks(b, 132, 60, 3)
	for _, mode := range []string{"relay", "ibd-update-each", "ibd"} {
		ibd := mode != "relay"
		resolveOnce := mode == "ibd"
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
					if err := peer.ValidateAndInsertBlock(block.Clone(), !resolveOnce, true); err != nil {
						b.Fatalf("block: %+v", err)
					}
				}
				if resolveOnce {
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
