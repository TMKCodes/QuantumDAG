package main

import (
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/daemon/pb"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/pkg/errors"
)

// TestDefaultAddressType pins that a Schnorr or ECDSA address has to be asked for.
func TestDefaultAddressType(t *testing.T) {
	for _, test := range []struct {
		flag       string
		includeAll bool
		want       pb.AddressType
	}{
		{"", false, pb.AddressType_ADDRESS_TYPE_MLDSA87},
		{" ", false, pb.AddressType_ADDRESS_TYPE_MLDSA87},
		{"p2pk", false, pb.AddressType_ADDRESS_TYPE_P2PK},
		{"mldsa44", false, pb.AddressType_ADDRESS_TYPE_MLDSA44},
		{"", true, pb.AddressType_ADDRESS_TYPE_UNSPECIFIED},
		{"mldsa65", true, pb.AddressType_ADDRESS_TYPE_MLDSA65},
	} {
		if got, err := requestedAddressType(test.flag, test.includeAll); err != nil || got != test.want {
			t.Errorf("--address-type %q, --include-all %t: %s, %v; want %s", test.flag, test.includeAll, got, err, test.want)
		}
	}
	if _, err := requestedAddressType("nonsense", false); err == nil {
		t.Error("an unknown address type was accepted")
	}
}

func TestExplainDefaultAddressType(t *testing.T) {
	const hint = "--address-type p2pk"
	noKeys := errors.New("the wallet has ML-DSA-87 keys for indexes below 0 only")
	if err := explainDefaultAddressType(noKeys, ""); !strings.Contains(err.Error(), hint) || !errors.Is(err, noKeys) {
		t.Errorf("missing advice or cause: %v", err)
	}
	if err := explainDefaultAddressType(noKeys, "mldsa87"); err != noKeys {
		t.Errorf("a chosen type got the advice: %v", err)
	}
	if err := explainDefaultAddressType(errors.New("wallet daemon is not synced yet"), ""); strings.Contains(err.Error(), hint) {
		t.Errorf("an unrelated error got the advice: %v", err)
	}
}

func TestAddressTypeFlagCoversEveryMLDSALevel(t *testing.T) {
	for _, level := range mldsa.Levels {
		name := strings.ToLower(strings.ReplaceAll(level.String(), "-", ""))
		for flag, want := range map[string]string{
			name: "ADDRESS_TYPE_" + strings.ToUpper(name), name + "-p2pkh": "ADDRESS_TYPE_" + strings.ToUpper(name),
			name + "-p2sh": "ADDRESS_TYPE_" + strings.ToUpper(name) + "_P2SH",
		} {
			if got, err := parseAddressTypeFlag(flag); err != nil || got.String() != want {
				t.Errorf("--address-type %s is %s, %v; want %s", flag, got, err, want)
			}
		}
	}
}
