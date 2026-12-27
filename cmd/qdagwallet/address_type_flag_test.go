package main

import (
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
)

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
