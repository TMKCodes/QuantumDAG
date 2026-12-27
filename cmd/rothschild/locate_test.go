package main

import (
	"encoding/hex"
	"path/filepath"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/keys"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/secp256k1"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// fakeBalances is a node whose UTXO index holds the given balances.
type fakeBalances struct {
	balances     map[string]uint64
	requestSizes []int
}

func (f *fakeBalances) GetBalancesByAddresses(addresses []string) (*appmessage.GetBalancesByAddressesResponseMessage, error) {
	f.requestSizes = append(f.requestSizes, len(addresses))
	entries := make([]*appmessage.BalancesByAddressesEntry, len(addresses))
	for i, address := range addresses {
		entries[i] = &appmessage.BalancesByAddressesEntry{Address: address, Balance: f.balances[address]}
	}
	return &appmessage.GetBalancesByAddressesResponseMessage{Entries: entries}, nil
}

// walletAddress returns the wallet's address at keychain/index in one of the forms WalletAddressesAtPath
// lists (0 P2PK, 1 P2PKH, 2 P2SH).
func walletAddress(t *testing.T, params *dagconfig.Params, file *keys.File, keychain uint8, index uint32, form int) string {
	t.Helper()
	forms, err := libqdagwallet.WalletAddressesAtPath(params, file.ExtendedPublicKeys, 1,
		libqdagwallet.WalletAddressPath(false, 0, keychain, index), file.ECDSA)
	if err != nil {
		t.Fatal(err)
	}
	return forms[form].String()
}

func openTestWallet(t *testing.T, params *dagconfig.Params, file *keys.File, kind keyType) *wallet {
	t.Helper()
	w, err := openWallet(params, file, testPassword, kind)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// The run spends the richest spendable address, wherever qdagwallet put it, and reports what it leaves.
func TestChooseRichestAddress(t *testing.T) {
	params := &dagconfig.TestnetParams
	for _, ecdsa := range []bool{false, true} {
		file := testWallet(t, params, ecdsa)
		node := &fakeBalances{balances: map[string]uint64{
			walletAddress(t, params, file, 0, 1, 0):  500,
			walletAddress(t, params, file, 1, 3, 0):  9_000, // change, the richest
			walletAddress(t, params, file, 0, 60, 0): 1,
			walletAddress(t, params, file, 0, 2, 1):  70, // P2PKH: not spendable
			walletAddress(t, params, file, 0, 2, 2):  7,  // P2SH: not spendable
		}}

		k, chosen, err := chooseKeys(node, openTestWallet(t, params, file, ""), nil)
		if err != nil {
			t.Fatal(err)
		}
		want := keyLocation{keychain: libqdagwallet.InternalKeychain, index: 3}
		if chosen.location != want || chosen.balance != 9_000 {
			t.Fatalf("ecdsa=%t: want %s with 9000, got %s with %d", ecdsa, want, chosen.location, chosen.balance)
		}
		if k.myAddress.String() != walletAddress(t, params, file, 1, 3, 0) {
			t.Fatalf("ecdsa=%t: the keys are not the chosen address's", ecdsa)
		}
		if chosen.otherFunded != 2 || chosen.otherBalance != 501 || chosen.stranded != 77 {
			t.Fatalf("ecdsa=%t: want 2 other funded addresses with 501 and 77 stranded, got %+v", ecdsa, chosen)
		}
	}
}

// A wallet with no coins gets the first address qdagwallet hands out, index 1, not index 0, which the
// wallet never shows.
func TestChooseUnfundedWallet(t *testing.T) {
	params := &dagconfig.TestnetParams
	file := testWallet(t, params, false)
	k, chosen, err := chooseKeys(&fakeBalances{}, openTestWallet(t, params, file, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	if chosen.location != (keyLocation{index: 1}) || chosen.balance != 0 {
		t.Fatalf("want receive index 1, got %+v", chosen)
	}
	if k.myAddress.String() != walletAddress(t, params, file, 0, 1, 0) {
		t.Fatal("the keys are not receive index 1's")
	}
}

func TestChooseRequestedIndex(t *testing.T) {
	params := &dagconfig.TestnetParams
	file := testWallet(t, params, false)
	node := &fakeBalances{balances: map[string]uint64{walletAddress(t, params, file, 0, 1, 0): 500}}
	index := uint32(4)
	k, chosen, err := chooseKeys(node, openTestWallet(t, params, file, ""), &index)
	if err != nil {
		t.Fatal(err)
	}
	if !chosen.requested || chosen.location != (keyLocation{index: 4}) || len(node.requestSizes) != 0 {
		t.Fatalf("--address-index must be used as given, without a search; got %+v after %d requests",
			chosen, len(node.requestSizes))
	}
	if k.myAddress.String() != walletAddress(t, params, file, 0, 4, 0) {
		t.Fatal("the keys are not receive index 4's")
	}
}

func TestChooseMLDSA44Address(t *testing.T) {
	params := &dagconfig.TestnetParams
	file := testWallet(t, params, false)
	hash, ok := file.MLDSA44.PublicKeyHash(libqdagwallet.ExternalKeychain, 2)
	if !ok {
		t.Fatal("no ML-DSA-44 key pool")
	}
	address, err := libqdagwallet.MLDSAAddress(mldsa.Level44, params, hash)
	if err != nil {
		t.Fatal(err)
	}
	node := &fakeBalances{balances: map[string]uint64{
		address.String():                        300,
		walletAddress(t, params, file, 0, 1, 0): 10_000, // Schnorr: not this run's key type
	}}
	k, chosen, err := chooseKeys(node, openTestWallet(t, params, file, keyTypeMLDSA44), nil)
	if err != nil {
		t.Fatal(err)
	}
	if chosen.location != (keyLocation{index: 2}) || k.myAddress.String() != address.String() {
		t.Fatalf("want the funded ML-DSA-44 address at index 2, got %s (%s)", chosen.location, k.myAddress)
	}
	if chosen.otherFunded != 0 || chosen.stranded != 0 {
		t.Fatalf("Schnorr coins are not the ML-DSA-44 run's to count, got %+v", chosen)
	}
}

// Without --key-type the search covers the wallet's ML-DSA-44 addresses too, so a wallet funded only
// there is spent with ML-DSA-44, and the richest address of either scheme wins.
func TestChooseMLDSA44AddressByDefault(t *testing.T) {
	params := &dagconfig.TestnetParams
	file := testWallet(t, params, false)
	mldsa44Address := func(keychain uint8, index uint32) string {
		hash, ok := file.MLDSA44.PublicKeyHash(keychain, index)
		if !ok {
			t.Fatal("no ML-DSA-44 key pool")
		}
		address, err := libqdagwallet.MLDSAAddress(mldsa.Level44, params, hash)
		if err != nil {
			t.Fatal(err)
		}
		return address.String()
	}

	node := &fakeBalances{balances: map[string]uint64{mldsa44Address(libqdagwallet.InternalKeychain, 5): 700}}
	k, chosen, err := chooseKeys(node, openTestWallet(t, params, file, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	if k.keyType != keyTypeMLDSA44 || chosen.kind != keyTypeMLDSA44 ||
		chosen.location != (keyLocation{keychain: libqdagwallet.InternalKeychain, index: 5}) ||
		k.myAddress.String() != mldsa44Address(libqdagwallet.InternalKeychain, 5) {
		t.Fatalf("want the funded ML-DSA-44 change address 5, got %s %s (%s)", chosen.kind, chosen.location, k.myAddress)
	}

	node = &fakeBalances{balances: map[string]uint64{
		mldsa44Address(libqdagwallet.ExternalKeychain, 3): 700,
		walletAddress(t, params, file, 0, 1, 0):           9_000,
	}}
	k, chosen, err = chooseKeys(node, openTestWallet(t, params, file, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	if k.keyType != keyTypeSchnorr || chosen.location != (keyLocation{index: 1}) ||
		chosen.otherFunded != 1 || chosen.otherBalance != 700 {
		t.Fatalf("want the richer Schnorr address with the ML-DSA-44 one counted as idle, got %s %+v", k.keyType, chosen)
	}

	// Unfunded, the run uses the wallet's own scheme at the first address qdagwallet hands out.
	k, chosen, err = chooseKeys(&fakeBalances{}, openTestWallet(t, params, file, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	if k.keyType != keyTypeSchnorr || chosen.location != (keyLocation{index: 1}) || len(chosen.searched) != 4 {
		t.Fatalf("want the Schnorr receive address 1 after searching its scheme and every ML-DSA level, got %s %+v", k.keyType, chosen)
	}
}

func TestChooseImportedKey(t *testing.T) {
	params := &dagconfig.TestnetParams
	keyPair, err := secp256k1.GenerateSchnorrKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	privateKey := keyPair.SerializePrivateKey()
	file, err := keys.NewImportedFile(params, libqdagwallet.ImportedKeyTypePrivateKey,
		hex.EncodeToString(privateKey[:]), nil, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	forms, err := libqdagwallet.ImportedKeyAddresses(params, file.ImportedKeys()[0].ExtendedPublicKey)
	if err != nil {
		t.Fatal(err)
	}
	node := &fakeBalances{balances: map[string]uint64{forms[0].String(): 42}}
	k, chosen, err := chooseKeys(node, openTestWallet(t, params, file, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	if chosen.location != (keyLocation{}) || chosen.balance != 42 || k.myAddress.String() != forms[0].String() {
		t.Fatalf("want the imported key's P2PK address, got %+v (%s)", chosen, k.myAddress)
	}
}

// The search covers each key chain past its last used index, as the wallet daemon scans, in requests of
// at most balanceBatchSize addresses.
func TestChooseScansPastLastUsedIndex(t *testing.T) {
	params := &dagconfig.TestnetParams
	file := testWallet(t, params, false)
	err := file.SetPath(params, filepath.Join(t.TempDir(), "keys.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	err = file.SetLastUsedExternalIndex(400)
	if err != nil {
		t.Fatal(err)
	}
	node := &fakeBalances{balances: map[string]uint64{walletAddress(t, params, file, 0, 400+scanGap, 0): 5}}
	_, chosen, err := chooseKeys(node, openTestWallet(t, params, file, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	if chosen.location != (keyLocation{index: 400 + scanGap}) {
		t.Fatalf("want the address %d past the last used index found, got %s", scanGap, chosen.location)
	}
	total := 0
	for _, size := range node.requestSizes {
		if size > balanceBatchSize {
			t.Fatalf("a request of %d addresses, over %d", size, balanceBatchSize)
		}
		total += size
	}
	// Three secp256k1 forms and two forms of each ML-DSA level per index.
	if want := 9 * ((400 + scanGap + 1) + (scanGap + 1)); total != want {
		t.Fatalf("want %d addresses queried, got %d", want, total)
	}
}
