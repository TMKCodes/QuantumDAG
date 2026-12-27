package main

import (
	"encoding/hex"
	"slices"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/keys"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/secp256k1"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/util"
)

// The run spends exactly the address qdagwallet shows for the index, so coins sent to the wallet's
// address are the run's coins, and the run's coins are in the wallet's balance.
func TestKeysAreTheWalletsAddress(t *testing.T) {
	params := &dagconfig.TestnetParams
	for _, ecdsa := range []bool{false, true} {
		file := testWallet(t, params, ecdsa)
		for _, index := range []uint32{0, 7} {
			path := libqdagwallet.WalletAddressPath(false, 0, libqdagwallet.ExternalKeychain, index)

			k, err := keysFromWallet(params, file, testPassword, "", index)
			if err != nil {
				t.Fatal(err)
			}
			walletAddresses, err := libqdagwallet.WalletAddressesAtPath(params, file.ExtendedPublicKeys, 1, path, ecdsa)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(walletAddresses, func(a util.Address) bool { return a.String() == k.myAddress.String() }) {
				t.Fatalf("ecdsa=%t index %d: %s is not one of the wallet's addresses %v", ecdsa, index, k.myAddress, walletAddresses)
			}
			if _, isECDSA := k.myAddress.(*util.AddressPublicKeyECDSA); isECDSA != ecdsa {
				t.Fatalf("ecdsa=%t: got a %T address", ecdsa, k.myAddress)
			}

			k, err = keysFromWallet(params, file, testPassword, keyTypeMLDSA44, index)
			if err != nil {
				t.Fatal(err)
			}
			hash, ok := file.MLDSA44.PublicKeyHash(libqdagwallet.ExternalKeychain, index)
			if !ok {
				t.Fatal("the wallet has no ML-DSA-44 key pool")
			}
			want, err := libqdagwallet.MLDSAAddress(mldsa.Level44, params, hash)
			if err != nil {
				t.Fatal(err)
			}
			if k.myAddress.String() != want.String() {
				t.Fatalf("ML-DSA-44 index %d: got %s, the wallet's is %s", index, k.myAddress, want)
			}
		}
	}
}

func TestKeysFromWalletRefusals(t *testing.T) {
	params := &dagconfig.TestnetParams
	schnorrWallet := testWallet(t, params, false)
	ecdsaWallet := testWallet(t, params, true)

	if _, err := keysFromWallet(params, schnorrWallet, "wrong password", "", 0); err == nil {
		t.Error("a wrong password must be refused")
	}
	if _, err := keysFromWallet(params, schnorrWallet, testPassword, keyTypeECDSA, 0); err == nil {
		t.Error("ECDSA keys from a Schnorr wallet must be refused: the wallet would not see their coins")
	}
	if _, err := keysFromWallet(params, ecdsaWallet, testPassword, keyTypeSchnorr, 0); err == nil {
		t.Error("Schnorr keys from an ECDSA wallet must be refused")
	}
	if _, err := keysFromWallet(params, schnorrWallet, testPassword, "rsa", 0); err == nil {
		t.Error("an unknown key type must be refused")
	}
	if _, err := keysFromWallet(&dagconfig.MainnetParams, schnorrWallet, testPassword, "", 0); err == nil {
		t.Error("a testnet wallet must be refused on mainnet")
	}
}

// A genkeypair key reaches qdagwallet with import-private-key, which makes an imported wallet.
func TestKeysFromImportedPrivateKey(t *testing.T) {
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

	k, err := keysFromWallet(params, file, testPassword, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, err := keyPair.SchnorrPublicKey()
	if err != nil {
		t.Fatal(err)
	}
	serialized, err := publicKey.Serialize()
	if err != nil {
		t.Fatal(err)
	}
	want, err := util.NewAddressPublicKey(serialized[:], params.Prefix)
	if err != nil {
		t.Fatal(err)
	}
	if k.myAddress.String() != want.String() {
		t.Fatalf("got %s, the imported key's address is %s", k.myAddress, want)
	}

	if _, err := keysFromWallet(params, file, testPassword, keyTypeMLDSA44, 0); err == nil {
		t.Error("an imported key has no ML-DSA-44 key")
	}
	if _, err := keysFromWallet(params, file, testPassword, "", 1); err == nil {
		t.Error("index 1 of a wallet with one imported key must be refused")
	}
}
