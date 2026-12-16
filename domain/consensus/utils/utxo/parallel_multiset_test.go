package utxo

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"runtime"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/multiset"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
)

// randomAcceptanceData builds blocks of transactions shaped like a merge set's: a coinbase first in
// each block, then transactions with one to three inputs and outputs, some of them not accepted and
// some accepted with an input that has no UTXO entry.
func randomAcceptanceData(random *rand.Rand, blocks, transactionsPerBlock int) externalapi.AcceptanceData {
	acceptanceData := make(externalapi.AcceptanceData, blocks)
	for b := range acceptanceData {
		blockAcceptanceData := &externalapi.BlockAcceptanceData{
			BlockHash: externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{byte(b)}),
		}
		for i := range transactionsPerBlock {
			transaction := &externalapi.DomainTransaction{SubnetworkID: subnetworks.SubnetworkIDNative}
			if i == 0 {
				transaction.SubnetworkID = subnetworks.SubnetworkIDCoinbase
				transaction.Payload = []byte{byte(b), byte(random.Int())}
			} else {
				for range 1 + random.Intn(3) {
					var transactionID [externalapi.DomainHashSize]byte
					random.Read(transactionID[:])
					input := &externalapi.DomainTransactionInput{
						PreviousOutpoint: externalapi.DomainOutpoint{
							TransactionID: *externalapi.NewDomainTransactionIDFromByteArray(&transactionID),
							Index:         uint32(random.Intn(4)),
						},
					}
					if random.Intn(20) != 0 {
						input.UTXOEntry = NewUTXOEntry(uint64(random.Intn(1_000_000)),
							&externalapi.ScriptPublicKey{Script: randomScript(random), Version: 0},
							random.Intn(10) == 0, uint64(random.Intn(1000)))
					}
					transaction.Inputs = append(transaction.Inputs, input)
				}
			}
			for range 1 + random.Intn(3) {
				transaction.Outputs = append(transaction.Outputs, &externalapi.DomainTransactionOutput{
					Value:           uint64(random.Intn(1_000_000)),
					ScriptPublicKey: &externalapi.ScriptPublicKey{Script: randomScript(random), Version: 0},
				})
			}
			blockAcceptanceData.TransactionAcceptanceData = append(blockAcceptanceData.TransactionAcceptanceData,
				&externalapi.TransactionAcceptanceData{Transaction: transaction, IsAccepted: random.Intn(8) != 0})
		}
		acceptanceData[b] = blockAcceptanceData
	}
	return acceptanceData
}

func randomScript(random *rand.Rand) []byte {
	script := make([]byte, 34)
	random.Read(script)
	return script
}

// TestParallelMultisetEqualsSerialReplay pins that ApplyAcceptanceDataToMultisetInParallel leaves the
// multiset with the same serialized bytes and hash as the serial replay, whatever the number of
// workers, from a starting multiset that already holds elements and has removals of its own.
func TestParallelMultisetEqualsSerialReplay(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	start := multiset.New()
	for i := range 50 {
		var element [8]byte
		binary.LittleEndian.PutUint64(element[:], uint64(i))
		start.Add(element[:])
		if i%7 == 0 {
			start.Remove(append(element[:], 1))
		}
	}

	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(0))
	for _, shape := range []struct{ blocks, transactionsPerBlock int }{{1, 1}, {1, 20}, {3, 60}, {4, 700}} {
		acceptanceData := randomAcceptanceData(random, shape.blocks, shape.transactionsPerBlock)
		const daaScore = 123456

		serial := start.Clone()
		err := ApplyAcceptanceDataToMultiset(serial, acceptanceData, daaScore)
		if err != nil {
			t.Fatalf("ApplyAcceptanceDataToMultiset: %+v", err)
		}

		for _, procs := range []int{1, 2, 3, 12} {
			runtime.GOMAXPROCS(procs)
			parallel := start.Clone()
			partials := 0
			err := ApplyAcceptanceDataToMultisetInParallel(parallel, acceptanceData, daaScore,
				func() MultisetWriter { partials++; return multiset.New() },
				func(partial MultisetWriter) { parallel.Combine(partial.(model.Multiset)) })
			if err != nil {
				t.Fatalf("ApplyAcceptanceDataToMultisetInParallel: %+v", err)
			}
			if !bytes.Equal(parallel.Serialize(), serial.Serialize()) || !parallel.Hash().Equal(serial.Hash()) {
				t.Fatalf("%d blocks of %d transactions on %d procs: parallel multiset %s differs from the serial "+
					"replay's %s", shape.blocks, shape.transactionsPerBlock, procs, parallel.Hash(), serial.Hash())
			}
			if shape.blocks*shape.transactionsPerBlock >= 1000 && procs > 1 && partials < 2 {
				t.Fatalf("%d blocks of %d transactions on %d procs ran on %d partial multisets, want several",
					shape.blocks, shape.transactionsPerBlock, procs, partials)
			}
		}
	}
}

func TestHighCoreCountUsesFinerMultisetPartition(t *testing.T) {
	acceptanceData := randomAcceptanceData(rand.New(rand.NewSource(3)), 1, 120)
	previousProcs := runtime.GOMAXPROCS(80)
	defer runtime.GOMAXPROCS(previousProcs)

	serial := multiset.New()
	if err := ApplyAcceptanceDataToMultiset(serial, acceptanceData, 1); err != nil {
		t.Fatalf("ApplyAcceptanceDataToMultiset: %+v", err)
	}

	parallel := multiset.New()
	partials := 0
	if err := ApplyAcceptanceDataToMultisetInParallel(parallel, acceptanceData, 1,
		func() MultisetWriter {
			partials++
			return multiset.New()
		},
		func(partial MultisetWriter) { parallel.Combine(partial.(model.Multiset)) },
	); err != nil {
		t.Fatalf("ApplyAcceptanceDataToMultisetInParallel: %+v", err)
	}
	if partials < 8 {
		t.Fatalf("high-core block used %d partial multisets, want at least 8", partials)
	}
	if !bytes.Equal(parallel.Serialize(), serial.Serialize()) || !parallel.Hash().Equal(serial.Hash()) {
		t.Fatalf("high-core parallel multiset %s differs from serial replay %s", parallel.Hash(), serial.Hash())
	}
}

func BenchmarkApplyAcceptanceDataToMultiset(b *testing.B) {
	acceptanceData := randomAcceptanceData(rand.New(rand.NewSource(2)), 3, 300)
	b.Run("serial", func(b *testing.B) {
		for b.Loop() {
			ms := multiset.New()
			_ = ApplyAcceptanceDataToMultiset(ms, acceptanceData, 1)
		}
	})
	b.Run("parallel", func(b *testing.B) {
		for b.Loop() {
			ms := multiset.New()
			_ = ApplyAcceptanceDataToMultisetInParallel(ms, acceptanceData, 1,
				func() MultisetWriter { return multiset.New() },
				func(partial MultisetWriter) { ms.Combine(partial.(model.Multiset)) })
		}
	})
}
