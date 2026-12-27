package main

import (
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/keys"
)

func TestMLDSA44BackupNotice(t *testing.T) {
	pool := &keys.MLDSAKeyPool{}
	multisig := &keys.File{
		ExtendedPublicKeys: []string{"a", "b"},
		MLDSA44Cosigners:   map[string]*keys.MLDSAKeyPool{"a": pool},
	}
	const network = "quantumdag-testnet"
	notice := mldsaBackupNotice(multisig, network)
	for _, want := range []string{
		"network (quantumdag-testnet) and secp256k1 signing mode (Schnorr)",
		"trusted export covering every cosigner and every used index on both key chains",
		"qdagwallet export-mldsa44-keys --output <file>",
		"Refresh the export after growing or importing pools",
		"qdagwallet import-mldsa44-keys --input <file>",
		"An available mnemonic can regenerate its own cosigner's pool",
		"qdagwallet generate-mldsa44-keys --count <n>",
	} {
		if !strings.Contains(notice, want) {
			t.Errorf("backup notice lacks %q: %q", want, notice)
		}
	}

	multisig.ECDSA = true
	if notice := mldsaBackupNotice(multisig, network); !strings.Contains(notice, "secp256k1 signing mode (ECDSA)") {
		t.Errorf("backup notice lacks the ECDSA signing mode: %q", notice)
	}

	for name, keysFile := range map[string]*keys.File{
		"a multisig wallet without ML-DSA-44 keys": {ExtendedPublicKeys: []string{"a", "b"}},
		"a single-sig wallet":                      {ExtendedPublicKeys: []string{"a"}, MLDSA44: pool},
	} {
		if notice := mldsaBackupNotice(keysFile, network); notice != "" {
			t.Fatalf("%s got a backup notice: %q", name, notice)
		}
	}
}
