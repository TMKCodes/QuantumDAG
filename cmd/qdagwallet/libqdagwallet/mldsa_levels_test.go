package libqdagwallet_test

import (
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig/dagtest"
	"github.com/QuantumDAG/QDAG/v2/util"
)

// TestMLDSALevelKeyDerivationIsPinned pins the mnemonic -> key derivation of the levels above
// ML-DSA-44, as TestMLDSA44KeyDerivationIsPinned does for that one. A failure is a compatibility break:
// restored wallets would no longer spend their coins.
func TestMLDSALevelKeyDerivationIsPinned(t *testing.T) {
	for _, tt := range []struct {
		level    mldsa.Level
		multisig bool
		want     string
	}{
		{mldsa.Level65, false, "8fe49c8c2af01a570727f1dbdb5de1da819449db2bd0cbb3b62e4c9e8b245a4d"},
		{mldsa.Level65, true, "9770eac3eace45de4ad97a656c9b6fd91a74aa0061f59ea35e8fb38bbe36d5fb"},
		{mldsa.Level87, false, "971f1939ca5cf17432f59fcf3a774f2cfbec164caa7d6e89b2898d86043d97b2"},
		{mldsa.Level87, true, "8a1b3fd5ef2e99327c70aa11a083b1e0bece59ee8a8c2be465e03f3e01a94f46"},
	} {
		hashes, err := libqdagwallet.MLDSAPublicKeyHashes(tt.level, mldsa44TestMnemonic, libqdagwallet.ExternalKeychain, 0, 1, tt.multisig)
		if err != nil {
			t.Fatalf("MLDSAPublicKeyHashes: %+v", err)
		}
		if got := hex.EncodeToString(hashes[0]); got != tt.want {
			t.Errorf("%s public key hash at m/0/0, multisig %t: got %s, want %s", tt.level, tt.multisig, got, tt.want)
		}
	}
}

// levelSpend is a coin of one ML-DSA level and the signers that spend it.
type levelSpend struct {
	address            util.Address
	redeemScript       []byte
	extendedPublicKeys []string
	minimumSignatures  uint32
	mnemonics          []string
}

func newLevelSingleSig(t *testing.T, params *dagconfig.Params, level mldsa.Level, p2sh bool) levelSpend {
	t.Helper()
	hashes, err := libqdagwallet.MLDSAPublicKeyHashes(level, mldsa44TestMnemonic, libqdagwallet.ExternalKeychain, 1, 1, false)
	if err != nil {
		t.Fatalf("MLDSAPublicKeyHashes: %+v", err)
	}
	extendedPublicKey, err := libqdagwallet.MasterPublicKeyFromMnemonic(params, mldsa44TestMnemonic, false)
	if err != nil {
		t.Fatalf("MasterPublicKeyFromMnemonic: %+v", err)
	}
	spend := levelSpend{
		extendedPublicKeys: []string{extendedPublicKey}, minimumSignatures: 1, mnemonics: []string{mldsa44TestMnemonic},
	}
	if p2sh {
		spend.redeemScript, err = libqdagwallet.MLDSASingleSigRedeemScript(level, hashes[0])
		if err != nil {
			t.Fatalf("MLDSASingleSigRedeemScript: %+v", err)
		}
		spend.address, err = libqdagwallet.MLDSAScriptHashAddress(level, params, hashes[0])
	} else {
		spend.address, err = libqdagwallet.MLDSAAddress(level, params, hashes[0])
	}
	if err != nil {
		t.Fatalf("address: %+v", err)
	}
	return spend
}

func newLevelMultiSig(t *testing.T, params *dagconfig.Params, level mldsa.Level, minimumSignatures uint32, keyCount int) levelSpend {
	t.Helper()
	spend := levelSpend{minimumSignatures: minimumSignatures}
	publicKeyHashes := make(map[string][]byte, keyCount)
	for i, cosigner := range newMLDSA44Cosigners(t, params, keyCount) {
		hashes, err := libqdagwallet.MLDSAPublicKeyHashes(level, cosigner.mnemonic, libqdagwallet.ExternalKeychain, 1, 1, true)
		if err != nil {
			t.Fatalf("MLDSAPublicKeyHashes: %+v", err)
		}
		publicKeyHashes[cosigner.extendedPublicKey] = hashes[0]
		spend.extendedPublicKeys = append(spend.extendedPublicKeys, cosigner.extendedPublicKey)
		if uint32(i) < minimumSignatures {
			spend.mnemonics = append(spend.mnemonics, cosigner.mnemonic)
		}
	}
	var err error
	spend.redeemScript, err = libqdagwallet.MLDSAMultiSigRedeemScript(level, publicKeyHashes, minimumSignatures)
	if err != nil {
		t.Fatalf("MLDSAMultiSigRedeemScript: %+v", err)
	}
	spend.address, err = libqdagwallet.MLDSAMultiSigAddress(params, spend.redeemScript)
	if err != nil {
		t.Fatalf("MLDSAMultiSigAddress: %+v", err)
	}
	return spend
}

// TestMLDSALevelWalletSpendEndToEnd walks a coin of every ML-DSA level and kind through the wallet path,
// mempool admission and consensus acceptance, up to the largest multisig the wallet makes.
func TestMLDSALevelWalletSpendEndToEnd(t *testing.T) {
	params := dagtest.MainnetParams()
	params.SkipProofOfWork = true
	params.BlockCoinbaseMaturity = 0

	for _, level := range mldsa.Levels {
		for name, spend := range map[string]levelSpend{
			"P2PKH":    newLevelSingleSig(t, &params, level, false),
			"P2SH":     newLevelSingleSig(t, &params, level, true),
			"2-of-3":   newLevelMultiSig(t, &params, level, 2, 3),
			"11-of-11": newLevelMultiSig(t, &params, level, txscript.MaxMLDSAMultiSigSignatures, txscript.MaxMLDSAMultiSigKeys),
		} {
			t.Run(fmt.Sprintf("%s %s", level, name), func(t *testing.T) {
				testLevelSpend(t, &params, spend)
			})
		}
	}
}

func testLevelSpend(t *testing.T, params *dagconfig.Params, spend levelSpend) {
	tc, teardown, err := consensus.NewFactory().NewTestConsensus(&consensus.Config{Params: *params}, "TestMLDSALevelWalletSpend")
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardown(false)

	script, err := txscript.PayToAddrScript(spend.address)
	if err != nil {
		t.Fatalf("PayToAddrScript: %+v", err)
	}
	fundingBlockHash, _, err := tc.AddBlock([]*externalapi.DomainHash{params.GenesisHash},
		&externalapi.DomainCoinbaseData{ScriptPublicKey: script}, nil)
	if err != nil {
		t.Fatalf("AddBlock: %+v", err)
	}
	coinBlockHash, _, err := tc.AddBlock([]*externalapi.DomainHash{fundingBlockHash}, nil, nil)
	if err != nil {
		t.Fatalf("AddBlock: %+v", err)
	}
	coinBlock, _, err := tc.GetBlock(coinBlockHash)
	if err != nil {
		t.Fatalf("GetBlock: %+v", err)
	}
	coin := coinBlock.Transactions[0].Outputs[0]

	transaction, err := libqdagwallet.CreateUnsignedTransaction(spend.extendedPublicKeys, spend.minimumSignatures,
		[]*libqdagwallet.Payment{{Address: spend.address, Amount: coin.Value - 1_000_000}},
		[]*libqdagwallet.UTXO{{
			Outpoint:       &externalapi.DomainOutpoint{TransactionID: *consensushashing.TransactionID(coinBlock.Transactions[0])},
			UTXOEntry:      utxo.NewUTXOEntry(coin.Value, coin.ScriptPublicKey, true, 0),
			DerivationPath: libqdagwallet.MLDSADerivationPath(libqdagwallet.ExternalKeychain, 1),
			RedeemScript:   spend.redeemScript,
		}}, nil)
	if err != nil {
		t.Fatalf("CreateUnsignedTransaction: %+v", err)
	}
	// Each signer in turn, as the cosigners pass the transaction around.
	for i, mnemonic := range spend.mnemonics {
		if _, err := libqdagwallet.ExtractTransaction(transaction, false); err == nil {
			t.Fatalf("extracted a spend with %d of %d signatures", i, spend.minimumSignatures)
		}
		transaction, err = libqdagwallet.Sign(params, []string{mnemonic}, transaction, false)
		if err != nil {
			t.Fatalf("Sign: %+v", err)
		}
	}
	tx, err := libqdagwallet.ExtractTransaction(transaction, false)
	if err != nil {
		t.Fatalf("ExtractTransaction: %+v", err)
	}

	if _, err := newMLDSA44TestMempool(tc).ValidateAndInsertTransaction(tx, false, false, true); err != nil {
		t.Fatalf("the mempool rejected the spend: %+v", err)
	}
	_, virtualChangeSet, err := tc.AddBlock([]*externalapi.DomainHash{coinBlockHash}, nil, []*externalapi.DomainTransaction{tx})
	if err != nil {
		t.Fatalf("AddBlock with the spend: %+v", err)
	}
	added := &externalapi.DomainOutpoint{TransactionID: *consensushashing.TransactionID(tx)}
	if !virtualChangeSet.VirtualUTXODiff.ToAdd().Contains(added) {
		t.Fatalf("the spend was not accepted in the DAG")
	}
}
