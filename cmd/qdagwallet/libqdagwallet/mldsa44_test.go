package libqdagwallet_test

import (
	"encoding/hex"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/consensusreference"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/mempool"
	miningmanagermodel "github.com/QuantumDAG/QDAG/v2/domain/miningmanager/model"
	"github.com/QuantumDAG/QDAG/v2/util"
)

// A fixed BIP39 test mnemonic (the "abandon ... art" vector), so derived keys can be pinned.
const mldsa44TestMnemonic = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon " +
	"abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon art"

// TestMLDSA44KeyDerivationIsPinned pins the mnemonic -> ML-DSA-44 key derivation. Changing it would
// leave every coin already sent to an ML-DSA-44 address of an existing wallet unspendable from a
// restored one, so a failure here is a compatibility break, not a stale fixture.
func TestMLDSA44KeyDerivationIsPinned(t *testing.T) {
	hashes, err := libqdagwallet.MLDSAPublicKeyHashes(mldsa.Level44, mldsa44TestMnemonic, libqdagwallet.ExternalKeychain, 0, 2, false)
	if err != nil {
		t.Fatalf("MLDSAPublicKeyHashes: %+v", err)
	}
	want := []string{
		"c2f4dc294c428b757c3d5b9d851deea40f96957c995d65743a2d4ad4b3647542",
		"3432ba86ed235c66924c0cb92b61c0f60eef7b136f29e3c079a22d7c7cdc3792",
	}
	for i, hash := range hashes {
		if got := hex.EncodeToString(hash); got != want[i] {
			t.Errorf("ML-DSA-44 public key hash at m/0/%d: got %s, want %s", i, got, want[i])
		}
	}

	// The pool and the signing path must agree on which key sits at a path.
	publicKey, _, err := libqdagwallet.MLDSAKeyFromMnemonic(mldsa.Level44, mldsa44TestMnemonic, libqdagwallet.MLDSADerivationPath(libqdagwallet.ExternalKeychain, 1), false)
	if err != nil {
		t.Fatalf("MLDSAKeyFromMnemonic: %+v", err)
	}
	if got := hex.EncodeToString(util.HashBlake2b(publicKey.Bytes())); got != hex.EncodeToString(hashes[1]) {
		t.Fatalf("MLDSAKeyFromMnemonic and MLDSAPublicKeyHashes disagree on m/0/1")
	}

	// The internal chain is a different key, not the external one reused.
	internal, err := libqdagwallet.MLDSAPublicKeyHashes(mldsa.Level44, mldsa44TestMnemonic, libqdagwallet.InternalKeychain, 1, 1, false)
	if err != nil {
		t.Fatalf("MLDSAPublicKeyHashes: %+v", err)
	}
	if hex.EncodeToString(internal[0]) == hex.EncodeToString(hashes[1]) {
		t.Fatalf("m/1/1 and m/0/1 derived the same ML-DSA-44 key")
	}
}

// mldsa44WalletSpend funds the ML-DSA-44 address at m/0/1 of mnemonic with a coinbase, then builds,
// signs and extracts a transaction spending it to the ML-DSA-44 address at m/1/1, exactly as the
// wallet daemon and the signer do.
func mldsa44WalletSpend(t *testing.T, tc testapi.TestConsensus, consensusConfig *consensus.Config, mnemonic string) (
	*externalapi.DomainTransaction, *externalapi.DomainHash,
) {
	t.Helper()
	params := &consensusConfig.Params
	sourcePath := libqdagwallet.MLDSADerivationPath(libqdagwallet.ExternalKeychain, 1)
	sourceHashes, err := libqdagwallet.MLDSAPublicKeyHashes(mldsa.Level44, mnemonic, libqdagwallet.ExternalKeychain, 1, 1, false)
	if err != nil {
		t.Fatalf("MLDSAPublicKeyHashes: %+v", err)
	}
	sourceAddress, err := libqdagwallet.MLDSAAddress(mldsa.Level44, params, sourceHashes[0])
	if err != nil {
		t.Fatalf("MLDSAAddress: %+v", err)
	}
	changeHashes, err := libqdagwallet.MLDSAPublicKeyHashes(mldsa.Level44, mnemonic, libqdagwallet.InternalKeychain, 1, 1, false)
	if err != nil {
		t.Fatalf("MLDSAPublicKeyHashes: %+v", err)
	}
	destinationAddress, err := libqdagwallet.MLDSAAddress(mldsa.Level44, params, changeHashes[0])
	if err != nil {
		t.Fatalf("MLDSAAddress: %+v", err)
	}
	sourceScript, err := txscript.PayToAddrScript(sourceAddress)
	if err != nil {
		t.Fatalf("PayToAddrScript: %+v", err)
	}

	fundingBlockHash, _, err := tc.AddBlock([]*externalapi.DomainHash{consensusConfig.GenesisHash},
		&externalapi.DomainCoinbaseData{ScriptPublicKey: sourceScript}, nil)
	if err != nil {
		t.Fatalf("AddBlock: %+v", err)
	}
	block1Hash, _, err := tc.AddBlock([]*externalapi.DomainHash{fundingBlockHash}, nil, nil)
	if err != nil {
		t.Fatalf("AddBlock: %+v", err)
	}
	block1, _, err := tc.GetBlock(block1Hash)
	if err != nil {
		t.Fatalf("GetBlock: %+v", err)
	}
	block1TxOut := block1.Transactions[0].Outputs[0]

	publicKey, err := libqdagwallet.MasterPublicKeyFromMnemonic(params, mnemonic, false)
	if err != nil {
		t.Fatalf("MasterPublicKeyFromMnemonic: %+v", err)
	}
	unsignedTransaction, err := libqdagwallet.CreateUnsignedTransaction([]string{publicKey}, 1,
		[]*libqdagwallet.Payment{{Address: destinationAddress, Amount: block1TxOut.Value - 100_000}},
		[]*libqdagwallet.UTXO{{
			Outpoint: &externalapi.DomainOutpoint{
				TransactionID: *consensushashing.TransactionID(block1.Transactions[0]),
				Index:         0,
			},
			UTXOEntry:      utxo.NewUTXOEntry(block1TxOut.Value, block1TxOut.ScriptPublicKey, true, 0),
			DerivationPath: sourcePath,
		}}, nil)
	if err != nil {
		t.Fatalf("CreateUnsignedTransaction: %+v", err)
	}

	signedTransaction, err := libqdagwallet.Sign(params, []string{mnemonic}, unsignedTransaction, false)
	if err != nil {
		t.Fatalf("Sign: %+v", err)
	}
	tx, err := libqdagwallet.ExtractTransaction(signedTransaction, false)
	if err != nil {
		t.Fatalf("ExtractTransaction: %+v", err)
	}
	return tx, block1Hash
}

func newMLDSA44TestMempool(tc testapi.TestConsensus) miningmanagermodel.Mempool {
	tcAsConsensus := tc.(externalapi.Consensus)
	tcAsConsensusPointer := &tcAsConsensus
	// These tests pin ML-DSA-44 script admission, not coin age: the coins they spend are a few DAA
	// old, so the input minimum-age policy is switched off here.
	mempoolConfig := mempool.DefaultConfig(tc.DAGParams())
	mempoolConfig.InputMinAgeDAAScore = 0
	return mempool.New(mempoolConfig, consensusreference.NewConsensusReference(&tcAsConsensusPointer))
}

// TestMLDSA44WalletSpendEndToEnd walks an ML-DSA-44 coin through the whole wallet path - key pool
// address, CreateUnsignedTransaction, Sign, ExtractTransaction - and into mempool admission and
// consensus acceptance, on a network where ML-DSA-44 is active from its first block.
func TestMLDSA44WalletSpendEndToEnd(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, consensusConfig *consensus.Config) {
		if consensusConfig.Name != dagconfig.MainnetParams.Name {
			return
		}
		consensusConfig.BlockCoinbaseMaturity = 0
		tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, "TestMLDSA44WalletSpendEndToEnd")
		if err != nil {
			t.Fatalf("Error setting up tc: %+v", err)
		}
		defer teardown(false)

		tx, block1Hash := mldsa44WalletSpend(t, tc, consensusConfig, mldsa44TestMnemonic)

		// The signature script is <PUSHDATA2 sig||hashtype> <PUSHDATA2 pubkey>, which is what the
		// mempool's standard signature script limit was sized for.
		if got := len(tx.Inputs[0].SignatureScript); got != 3739 {
			t.Fatalf("ML-DSA-44 signature script is %d bytes, want 3739", got)
		}
		if tx.Inputs[0].SigOpCount != 1 {
			t.Fatalf("ML-DSA-44 input SigOpCount is %d, want 1", tx.Inputs[0].SigOpCount)
		}

		if _, err := newMLDSA44TestMempool(tc).ValidateAndInsertTransaction(tx, false, false, true); err != nil {
			t.Fatalf("mempool rejected the ML-DSA-44 spend: %+v", err)
		}

		_, virtualChangeSet, err := tc.AddBlock([]*externalapi.DomainHash{block1Hash}, nil, []*externalapi.DomainTransaction{tx})
		if err != nil {
			t.Fatalf("AddBlock with the ML-DSA-44 spend: %+v", err)
		}
		added := &externalapi.DomainOutpoint{TransactionID: *consensushashing.TransactionID(tx), Index: 0}
		if !virtualChangeSet.VirtualUTXODiff.ToAdd().Contains(added) {
			t.Fatalf("the ML-DSA-44 spend wasn't accepted in the DAG")
		}
	})
}

// TestMLDSA44SignRefusesForeignInput pins that a mnemonic whose key at the input's path does not hash
// to the output's key hash signs nothing, rather than producing a signature consensus would reject.
func TestMLDSA44SignRefusesForeignInput(t *testing.T) {
	otherMnemonic, err := libqdagwallet.CreateMnemonic()
	if err != nil {
		t.Fatalf("CreateMnemonic: %+v", err)
	}
	params := &dagconfig.MainnetParams
	hashes, err := libqdagwallet.MLDSAPublicKeyHashes(mldsa.Level44, mldsa44TestMnemonic, libqdagwallet.ExternalKeychain, 1, 1, false)
	if err != nil {
		t.Fatalf("MLDSAPublicKeyHashes: %+v", err)
	}
	address, err := libqdagwallet.MLDSAAddress(mldsa.Level44, params, hashes[0])
	if err != nil {
		t.Fatalf("MLDSAAddress: %+v", err)
	}
	script, err := txscript.PayToAddrScript(address)
	if err != nil {
		t.Fatalf("PayToAddrScript: %+v", err)
	}
	otherPublicKey, err := libqdagwallet.MasterPublicKeyFromMnemonic(params, otherMnemonic, false)
	if err != nil {
		t.Fatalf("MasterPublicKeyFromMnemonic: %+v", err)
	}
	unsignedTransaction, err := libqdagwallet.CreateUnsignedTransaction([]string{otherPublicKey}, 1,
		[]*libqdagwallet.Payment{{Address: address, Amount: 1000}},
		[]*libqdagwallet.UTXO{{
			Outpoint:       &externalapi.DomainOutpoint{Index: 0},
			UTXOEntry:      utxo.NewUTXOEntry(100_000, script, false, 0),
			DerivationPath: libqdagwallet.MLDSADerivationPath(libqdagwallet.ExternalKeychain, 1),
		}}, nil)
	if err != nil {
		t.Fatalf("CreateUnsignedTransaction: %+v", err)
	}
	if _, err := libqdagwallet.Sign(params, []string{otherMnemonic}, unsignedTransaction, false); err == nil {
		t.Fatalf("a foreign mnemonic signed an ML-DSA-44 input it does not own")
	}
}

func TestMLDSA44CheckOwnership(t *testing.T) {
	hashes, err := libqdagwallet.MLDSAPublicKeyHashes(mldsa.Level44, mldsa44TestMnemonic, libqdagwallet.ExternalKeychain, 0, 2, false)
	if err != nil {
		t.Fatal(err)
	}
	path := libqdagwallet.MLDSADerivationPath(libqdagwallet.ExternalKeychain, 0)
	if err := libqdagwallet.MLDSACheckOwnership(mldsa.Level44, mldsa44TestMnemonic, path, hashes[0]); err != nil {
		t.Fatalf("own hash: %v", err)
	}
	if err := libqdagwallet.MLDSACheckOwnership(mldsa.Level44, mldsa44TestMnemonic, path, hashes[1]); err == nil {
		t.Fatal("accepted the next index's hash")
	}
}
