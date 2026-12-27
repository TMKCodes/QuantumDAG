package server

import (
	"bytes"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/keys"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet/serialization"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/util/txmass"
)

// TestMLDSA44AddressFormsInTheDaemon pins, for each single-sig ML-DSA-44 address form, that the
// address the daemon scans and hands out is one the wallet can sign for with the key pool's
// mnemonic, that the unsigned transaction carries what the signer needs (the redeem script for
// P2SH), and that the mass estimated before signing - which sizes sends and compounds - is the mass
// of the signed transaction.
func TestMLDSA44AddressFormsInTheDaemon(t *testing.T) {
	params := &dagconfig.MainnetParams
	mnemonic, err := libqdagwallet.CreateMnemonic()
	if err != nil {
		t.Fatalf("CreateMnemonic: %+v", err)
	}
	extendedPublicKey, err := libqdagwallet.MasterPublicKeyFromMnemonic(params, mnemonic, false)
	if err != nil {
		t.Fatalf("MasterPublicKeyFromMnemonic: %+v", err)
	}
	pool, err := keys.NewMLDSAKeyPool(mldsa.Level44, mnemonic, 3, false)
	if err != nil {
		t.Fatalf("NewMLDSAKeyPool: %+v", err)
	}
	s := &server{
		params:           params,
		keysFile:         &keys.File{ExtendedPublicKeys: []string{extendedPublicKey}, MinimumSignatures: 1, MLDSA44: pool},
		shutdown:         make(chan struct{}),
		addressSet:       make(walletAddressSet),
		txMassCalculator: txmass.NewCalculator(params.MassPerTxByte, params.MassPerScriptPubKeyByte, params.MassPerSigOp),
	}

	scanned := s.mldsaWalletAddressesForScan(&walletAddress{index: 2, keyChain: libqdagwallet.ExternalKeychain})
	if len(scanned) != 2 {
		t.Fatalf("scanned %d ML-DSA-44 addresses at one index, want 2 (P2PKH, P2SH)", len(scanned))
	}
	wantScriptClass := map[libqdagwallet.MLDSAAddressForm]txscript.ScriptClass{
		libqdagwallet.MLDSAAddressFormP2PKH: txscript.PubKeyHashMLDSA44Ty,
		libqdagwallet.MLDSAAddressFormP2SH:  txscript.ScriptHashTy,
	}
	seen := make(map[string]bool)
	for _, walletAddr := range scanned {
		address, err := s.mldsaAddress(walletAddr)
		if err != nil {
			t.Fatalf("mldsaAddress(%s): %+v", walletAddr.mldsaForm, err)
		}
		if seen[address.String()] {
			t.Fatalf("two ML-DSA-44 forms at one index share the address %s", address)
		}
		seen[address.String()] = true
		scriptPublicKey, err := txscript.PayToAddrScript(address)
		if err != nil {
			t.Fatalf("PayToAddrScript: %+v", err)
		}
		if got := txscript.GetScriptClass(scriptPublicKey.Script); got != wantScriptClass[walletAddr.mldsaForm] {
			t.Fatalf("the %s address pays a %s script", walletAddr.mldsaForm, got)
		}

		coin, err := s.libqdagwalletUTXO(&externalapi.DomainOutpoint{Index: 0},
			utxo.NewUTXOEntry(10_000_000, scriptPublicKey, false, 0), walletAddr)
		if err != nil {
			t.Fatalf("libqdagwalletUTXO: %+v", err)
		}
		if (coin.RedeemScript != nil) != (walletAddr.mldsaForm == libqdagwallet.MLDSAAddressFormP2SH) {
			t.Fatalf("the %s coin carries redeem script %x", walletAddr.mldsaForm, coin.RedeemScript)
		}
		if _, isMLDSA := highestMLDSALevel([]*libqdagwallet.UTXO{coin}); !isMLDSA {
			t.Fatalf("a %s coin is not recognised as ML-DSA-44, so its change would go to a secp256k1 address",
				walletAddr.mldsaForm)
		}

		unsignedTransaction, err := libqdagwallet.CreateUnsignedTransaction(s.keysFile.ExtendedPublicKeys, 1,
			[]*libqdagwallet.Payment{{Address: address, Amount: 9_000_000}}, []*libqdagwallet.UTXO{coin}, nil)
		if err != nil {
			t.Fatalf("CreateUnsignedTransaction: %+v", err)
		}
		partiallySignedTransaction, err := serialization.DeserializePartiallySignedTransaction(unsignedTransaction)
		if err != nil {
			t.Fatalf("DeserializePartiallySignedTransaction: %+v", err)
		}
		estimatedMass, err := s.estimateMassAfterSignatures(partiallySignedTransaction)
		if err != nil {
			t.Fatalf("estimateMassAfterSignatures: %+v", err)
		}

		signedTransaction, err := libqdagwallet.Sign(params, []string{mnemonic}, unsignedTransaction, false)
		if err != nil {
			t.Fatalf("Sign the %s coin: %+v", walletAddr.mldsaForm, err)
		}
		tx, err := libqdagwallet.ExtractTransaction(signedTransaction, false)
		if err != nil {
			t.Fatalf("ExtractTransaction: %+v", err)
		}
		if mass := s.txMassCalculator.CalculateTransactionMass(tx); mass != estimatedMass {
			t.Fatalf("the %s spend estimated %d mass before signing and has %d", walletAddr.mldsaForm, estimatedMass, mass)
		}
		if walletAddr.mldsaForm == libqdagwallet.MLDSAAddressFormP2SH &&
			!bytes.HasSuffix(tx.Inputs[0].SignatureScript, coin.RedeemScript) {
			t.Fatalf("the P2SH spend does not end with its redeem script")
		}
	}
}
