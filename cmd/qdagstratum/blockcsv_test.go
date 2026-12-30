package main

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagstratum/bridge"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// TestBlockCSV pins the rows of found blocks, and that a restart appends without a second header.
func TestBlockCSV(t *testing.T) {
	params := dagconfig.MainnetParams
	params.DeflationaryPhaseDaaScore = 1000
	params.PreDeflationaryPhaseBaseSubsidy = 1_250_000_001
	path := filepath.Join(t.TempDir(), "blocks.csv")
	hash := externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{1})
	found := time.Date(2026, 1, 2, 5, 4, 5, 6_000_000, time.FixedZone("", 2*60*60))

	for _, worker := range []string{"rig,1", "=1+1"} {
		blocks, err := openBlockCSV(path, &params)
		if err != nil {
			t.Fatal(err)
		}
		err = blocks.add(bridge.FoundBlock{Time: found, Hash: hash, DAAScore: 10, Wallet: "quantumdag:w", Worker: worker})
		if err != nil {
			t.Fatal(err)
		}
		if err := blocks.close(); err != nil {
			t.Fatal(err)
		}
	}

	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	rows, err := csv.NewReader(file).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	row := func(worker string) []string {
		return []string{"2026-01-02T03:04:05.006Z", hash.String(), "10", "quantumdag:w", worker, "12.50000001", "0", "0"}
	}
	expected := [][]string{blocksCSVHeader, row("rig,1"), row("'=1+1")}
	if !reflect.DeepEqual(rows, expected) {
		t.Fatalf("got the rows %q, expected %q", rows, expected)
	}
}
