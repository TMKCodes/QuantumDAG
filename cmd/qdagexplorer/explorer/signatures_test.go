package explorer

import (
	"bytes"
	"context"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/util"
	"github.com/QuantumDAG/QDAG/v2/util/txmass"
	"github.com/cockroachdb/pebble/v2"
	"github.com/cockroachdb/pebble/v2/vfs"
)

var testMass = txmass.NewCalculator(1, 10, 1000)

func newTestStore(t *testing.T) *Store {
	store, err := OpenStore("", &pebble.Options{FS: vfs.NewMem()})
	if err != nil {
		t.Fatalf("OpenStore: %+v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func scriptFor(t *testing.T, address util.Address, err error) *externalapi.ScriptPublicKey {
	t.Helper()
	if err != nil {
		t.Fatalf("address: %+v", err)
	}
	script, err := txscript.PayToAddrScript(address)
	if err != nil {
		t.Fatalf("PayToAddrScript: %+v", err)
	}
	return script
}

// testCoins returns coins of ordinary addresses, and coins whose signature scripts say more than a signature.
func testCoins(t *testing.T) (ordinary, others []Coin) {
	prefix := dagconfig.SimnetParams.Prefix
	hash := bytes.Repeat([]byte{7}, 32)
	publicKey, err := util.NewAddressPublicKey(hash, prefix)
	ordinary = append(ordinary, Coin{Amount: 5, Script: scriptFor(t, publicKey, err)})
	mldsa, err := util.NewAddressPublicKeyHashMLDSA44FromHash(hash, prefix)
	ordinary = append(ordinary, Coin{Amount: 5, Script: scriptFor(t, mldsa, err)})
	mldsa65, err := util.NewAddressPublicKeyHashMLDSA65FromHash(hash, prefix)
	ordinary = append(ordinary, Coin{Amount: 5, Script: scriptFor(t, mldsa65, err)})
	mldsa87, err := util.NewAddressPublicKeyHashMLDSA87FromHash(hash, prefix)
	ordinary = append(ordinary, Coin{Amount: 5, Script: scriptFor(t, mldsa87, err)})
	scriptHash, err := util.NewAddressScriptHashFromHash(hash, prefix)
	others = append(others, Coin{Amount: 5, Script: scriptFor(t, scriptHash, err)})
	return ordinary, append(others,
		Coin{Amount: 5, Script: &externalapi.ScriptPublicKey{Script: []byte{txscript.OpTrue}}},
		Coin{Amount: 5, Script: &externalapi.ScriptPublicKey{Version: 1, Script: ordinary[0].Script.Script}},
		Coin{}) // one the node does not know either
}

func spend(coins []Coin, salt byte) *externalapi.DomainTransaction {
	transaction := &externalapi.DomainTransaction{
		SubnetworkID: subnetworks.SubnetworkIDNative,
		Outputs:      []*externalapi.DomainTransactionOutput{{Value: 4, ScriptPublicKey: coins[0].Script}},
	}
	for i := range coins {
		transaction.Inputs = append(transaction.Inputs, &externalapi.DomainTransactionInput{
			PreviousOutpoint: externalapi.DomainOutpoint{Index: uint32(i)}, SigOpCount: 1,
			SignatureScript: bytes.Repeat([]byte{salt, byte(i)}, 1866),
		})
	}
	return transaction
}

func TestSignatureType(t *testing.T) {
	hash := bytes.Repeat([]byte{7}, 32)
	build := func(script []byte, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatalf("%+v", err)
		}
		return script
	}
	output := func(script []byte) *externalapi.ScriptPublicKey { return &externalapi.ScriptPublicKey{Script: script} }
	checkSig := func(opcode byte) []byte { return append(append([]byte{txscript.OpData32}, hash...), opcode) }

	ordinary, others := testCoins(t)
	for i, want := range []string{"Schnorr", "ML-DSA-44", "ML-DSA-65", "ML-DSA-87"} {
		// Also without the signature, which the index leaves out
		if kind, multisig := signatureTypeOf(ordinary[i].Script, nil); kind != want || multisig != "" {
			t.Errorf("ordinary coin %d: %q and %q, want %q", i, kind, multisig, want)
		}
	}
	for i := range others {
		if kind, multisig := signatureTypeOf(others[i].Script, nil); kind != "" || multisig != "" {
			t.Errorf("other coin %d: %q and %q, want nothing", i, kind, multisig)
		}
	}

	key32, key33 := hash, append([]byte{2}, hash...)
	branches := append(append([]byte{txscript.OpIf}, checkSig(txscript.OpCheckSig)...), txscript.OpElse, txscript.OpTrue, txscript.OpEndIf)
	for name, test := range map[string]struct {
		redeem         []byte
		kind, multisig string
	}{
		"Schnorr multisig":   {build(txscript.PayToMultiSigScript([][]byte{key32, key32, key32}, 2, false)), "Schnorr", "2 of 3"},
		"ECDSA multisig":     {build(txscript.PayToMultiSigScript([][]byte{key33, key33}, 1, true)), "ECDSA", "1 of 2"},
		"ML-DSA-65 multisig": {build(txscript.MultiSigMLDSARedeemScript(mldsa.Level65, [][]byte{hash, hash, hash}, 2)), "ML-DSA-65", "2 of 3"},
		"ML-DSA-87 multisig": {build(txscript.MultiSigMLDSARedeemScript(mldsa.Level87, [][]byte{hash, hash}, 2)), "ML-DSA-87", "2 of 2"},
		"a single key":       {checkSig(txscript.OpCheckSigECDSA), "ECDSA", ""},
		"branches":           {branches, "", ""},
		"no signature":       {[]byte{txscript.OpTrue}, "", ""},
	} {
		signatureScript := build(txscript.PayToScriptHashSignatureScript(test.redeem, []byte{txscript.OpTrue}))
		scriptHash := output(build(txscript.PayToScriptHashScript(test.redeem)))
		if kind, multisig := signatureTypeOf(scriptHash, signatureScript); kind != test.kind || multisig != test.multisig {
			t.Errorf("%s: %q and %q, want %q and %q", name, kind, multisig, test.kind, test.multisig)
		}
	}
}

func TestOmitSignatures(t *testing.T) {
	ordinary, others := testCoins(t)
	coins := append(append([]Coin{}, ordinary...), others...)
	whole := spend(coins, 1)
	hash, id, mass := consensushashing.TransactionHash(whole).String(), consensushashing.TransactionID(whole), testMass.CalculateTransactionMass(whole)

	data, err := omitSignatures(whole, coins).encode()
	if err != nil {
		t.Fatalf("encode: %+v", err)
	}
	stored, err := decodeTransaction(data)
	if err != nil {
		t.Fatalf("decodeTransaction: %+v", err)
	}
	for i, input := range stored.Inputs {
		if len(whole.Inputs[i].SignatureScript) != 3732 {
			t.Fatalf("input %d of the original changed", i)
		}
		want := whole.Inputs[i].SignatureScript
		if i < len(ordinary) {
			want = nil
		}
		if !bytes.Equal(input.SignatureScript, want) {
			t.Errorf("input %d has a signature script of %d bytes, want %d", i, len(input.SignatureScript), len(want))
		}
	}
	if stored.transactionHash() != hash || stored.mass(testMass) != mass || !consensushashing.TransactionID(stored.DomainTransaction).Equal(id) {
		t.Errorf("the hash is %s, the mass %d; want %s and %d, and the same ID", stored.transactionHash(), stored.mass(testMass), hash, mass)
	}
	for length := range 40 {
		if _, err := decodeTransaction(data[:length+1]); err == nil {
			t.Errorf("a record cut to %d bytes was read", length+1)
		}
	}

	// Nothing to leave out: the record is as it was before there was a choice
	data, err = omitSignatures(spend(others, 1), others[:]).encode()
	if err != nil || data[0] == omittedMarker {
		t.Errorf("a transaction with nothing to leave out starts with %d: %v", data[0], err)
	}
}

func storedBody(t *testing.T, store *Store, id Hash) *signedTransaction {
	t.Helper()
	view := store.View()
	defer view.Close()
	body, err := lookup(view, transactionKey(id, partBody), decodeTransaction)
	if err != nil || body == nil {
		t.Fatalf("transaction %s: %v, %+v", id, body, err)
	}
	return body
}

// TestStoreParallelTransaction has a transaction in several blocks, of which one gets it accepted.
func TestStoreParallelTransaction(t *testing.T) {
	ordinary, _ := testCoins(t)
	transaction := spend(ordinary, 1)
	id := txIDOf(consensushashing.TransactionID(transaction))
	for _, keep := range []bool{false, true} {
		store := newTestStore(t)
		store.keepSignatures = keep
		write := func(f func(w *writer) error) {
			w := newWriter(store, &State{}, nil)
			if err := f(w); err != nil {
				t.Fatalf("%+v", err)
			}
			if _, err := w.commit(); err != nil {
				t.Fatalf("commit: %+v", err)
			}
		}
		require := func(isWhole bool) {
			t.Helper()
			if body := storedBody(t, store, id); (body.omitted == nil) != isWhole {
				t.Errorf("keep signatures %t: stored whole is %t, want %t", keep, body.omitted == nil, isWhole)
			}
		}
		unaccepted := func(w *writer) error { return w.storeUnaccepted(id, transaction) }
		write(unaccepted)
		require(true)
		write(func(w *writer) error {
			if err := w.storeAccepted(id, transaction, ordinary); err != nil {
				return err
			}
			if err := w.set(transactionKey(id, partAcceptance), (&Acceptance{Inputs: ordinary}).encode()); err != nil {
				return err
			}
			return unaccepted(w)
		})
		require(keep)
		write(unaccepted)
		require(keep)
	}
}

func TestUpgradeOmitsSignatures(t *testing.T) {
	ordinary, others := testCoins(t)
	for _, keep := range []bool{false, true} {
		store := newTestStore(t)
		state := &State{Schema: upgradableSchema, Network: "n", Cursor: "c", Blocks: 7}
		type stored struct {
			id        Hash
			hash      string
			mass      uint64
			isOmitted bool
		}
		var all []stored
		batch := store.db.NewBatch()
		// More than fits in one batch of the upgrade
		for i := range 1500 {
			coins := ordinary
			if i%3 == 0 {
				coins = others
			}
			transaction := spend(coins, byte(i))
			transaction.LockTime = uint64(i)
			id := txIDOf(consensushashing.TransactionID(transaction))
			whole := &signedTransaction{DomainTransaction: transaction}
			data, err := whole.encode()
			if err != nil {
				t.Fatalf("encode: %+v", err)
			}
			isAccepted := i%5 != 0
			_ = batch.Set(transactionKey(id, partBody), data, nil)
			_ = batch.Set(append(transactionKey(id, partBlock), id[:]...), (&TransactionBlock{}).encodeValue(), nil)
			if isAccepted {
				_ = batch.Set(transactionKey(id, partAcceptance), (&Acceptance{Inputs: coins}).encode(), nil)
			}
			all = append(all, stored{id: id, hash: whole.transactionHash(), mass: whole.mass(testMass), isOmitted: isAccepted && i%3 != 0 && !keep})
		}
		if err := batch.Commit(pebble.NoSync); err != nil {
			t.Fatalf("Commit: %+v", err)
		}

		if !keep {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if _, err := store.upgrade(ctx, state); err == nil {
				t.Fatalf("an interrupted upgrade said it was done")
			}
			view := store.View()
			var err error
			state, err = view.State()
			view.Close()
			if err != nil || state.Schema != schemaVersion || !state.OmittingSignatures {
				t.Fatalf("after an interruption the state is %+v: %v", state, err)
			}
		}
		store.keepSignatures = keep
		upgraded, err := store.upgrade(context.Background(), state)
		if err != nil {
			t.Fatalf("upgrade: %+v", err)
		}
		if upgraded.Schema != schemaVersion || upgraded.OmittingSignatures || upgraded.Blocks != 7 || upgraded.Cursor != "c" {
			t.Errorf("the state is %+v", upgraded)
		}
		for _, want := range all {
			body := storedBody(t, store, want.id)
			if body.transactionHash() != want.hash || body.mass(testMass) != want.mass || (body.omitted != nil) != want.isOmitted {
				t.Fatalf("keep signatures %t: transaction %s has hash %s, mass %d, omitted %v; want %+v", keep, want.id,
					body.transactionHash(), body.mass(testMass), body.omitted, want)
			}
		}
	}
}
