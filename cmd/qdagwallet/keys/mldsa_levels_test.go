package keys

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// TestNewWalletHoldsEveryMLDSALevel pins that a new wallet has keys of every level, that they survive a
// save, and that the file recognises its own addresses of each.
func TestNewWalletHoldsEveryMLDSALevel(t *testing.T) {
	params := &dagconfig.MainnetParams
	file, err := NewFileFromMnemonic(params, mustMnemonic(t), "password")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "keys.json")
	if err := file.SetPath(params, path, true); err != nil {
		t.Fatal(err)
	}
	if err := file.Save(); err != nil {
		t.Fatal(err)
	}
	read, err := ReadKeysFile(params, path)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, level := range mldsa.Levels {
		pool := read.MLDSAKeyPool(level)
		if pool.Size() != libqdagwallet.DefaultMLDSAKeyPoolSize || !pool.agreesWith(file.MLDSAKeyPool(level)) {
			t.Fatalf("%s: the pool read back has %d keys or differs", level, pool.Size())
		}
		hash, _ := pool.PublicKeyHash(libqdagwallet.InternalKeychain, 3)
		if seen[string(hash)] {
			t.Fatalf("%s shares a key hash with another level", level)
		}
		seen[string(hash)] = true
		native, err := libqdagwallet.MLDSAAddress(level, params, hash)
		if err != nil {
			t.Fatal(err)
		}
		p2sh, err := libqdagwallet.MLDSAScriptHashAddress(level, params, hash)
		if err != nil {
			t.Fatal(err)
		}
		for _, address := range []string{native.String(), p2sh.String()} {
			if owned, err := read.OwnsAddressAt(params, "m/1/3", address); err != nil || !owned {
				t.Errorf("%s address %s is not recognised: %v", level, address, err)
			}
			if owned, _ := read.OwnsAddressAt(params, "m/1/4", address); owned {
				t.Errorf("%s address %s is recognised at another index", level, address)
			}
		}
	}
}

// TestFileWithoutStrongerLevelsIsUnchanged pins that a wallet without the new keys keeps writing a file
// older versions, which refuse unknown fields, can read.
func TestFileWithoutStrongerLevelsIsUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.json")
	if err := newTestFile(t, path, 1).Save(); err != nil {
		t.Fatal(err)
	}
	encoded, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("mldsa")) {
		t.Fatalf("the file names ML-DSA keys it does not have: %s", encoded)
	}
}

// TestCosignerExchangeKeepsLevelsApart pins that one level's exchange file is refused as another's:
// hashes imported at the wrong level make addresses nobody can spend from.
func TestCosignerExchangeKeepsLevelsApart(t *testing.T) {
	params := &dagconfig.MainnetParams
	mnemonics := []string{mustMnemonic(t), mustMnemonic(t)}
	wallets := make([]*File, 2)
	extendedPublicKeys := make([]string, 2)
	for i, mnemonic := range mnemonics {
		var err error
		extendedPublicKeys[i], err = libqdagwallet.MasterPublicKeyFromMnemonic(params, mnemonic, true)
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, mnemonic := range mnemonics {
		wallets[i] = newTestFile(t, filepath.Join(t.TempDir(), "keys.json"), 2)
		wallets[i].ExtendedPublicKeys = extendedPublicKeys
		index, err := libqdagwallet.MinimumCosignerIndex(extendedPublicKeys[i:i+1], extendedPublicKeys)
		if err != nil {
			t.Fatal(err)
		}
		wallets[i].CosignerIndex = index
		for _, level := range mldsa.Levels {
			pool, err := NewMLDSAKeyPool(level, mnemonic, 3, true)
			if err != nil {
				t.Fatal(err)
			}
			wallets[i].SetMLDSACosigners(level, map[string]*MLDSAKeyPool{extendedPublicKeys[i]: pool})
		}
	}

	for _, level := range mldsa.Levels {
		path := filepath.Join(t.TempDir(), "exchange.json")
		if _, err := wallets[1].ExportMLDSACosigners(level, params, path); err != nil {
			t.Fatal(err)
		}
		for _, other := range mldsa.Levels {
			if other == level {
				continue
			}
			_, err := wallets[0].ImportMLDSACosigners(other, params, path)
			if err == nil || !strings.Contains(err.Error(), "holds "+level.String()+" keys, not "+other.String()) {
				t.Fatalf("importing %s keys as %s returned %v", level, other, err)
			}
			if len(wallets[0].MLDSACosigners(other)) > 1 && other > level {
				t.Fatalf("a refused import changed the %s keys", other)
			}
		}
		if _, err := wallets[0].MLDSAMultiSigPublicKeyHashes(level, 0, 2); err == nil {
			t.Fatalf("%s: complete before the import", level)
		}
		if count, err := wallets[0].ImportMLDSACosigners(level, params, path); err != nil || count != 1 {
			t.Fatalf("%s: imported %d pools, %v", level, count, err)
		}
		if _, err := wallets[0].MLDSAMultiSigPublicKeyHashes(level, 0, 2); err != nil {
			t.Fatalf("%s: %v", level, err)
		}
	}
}

func mustMnemonic(t *testing.T) string {
	t.Helper()
	mnemonic, err := libqdagwallet.CreateMnemonic()
	if err != nil {
		t.Fatal(err)
	}
	return mnemonic
}
