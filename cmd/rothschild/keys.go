package main

import (
	"bytes"
	"fmt"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/keys"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet/bip32"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/secp256k1"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/util"
	"github.com/pkg/errors"
)

// keyType is the signature scheme the run spends with, and so the form of its address.
type keyType string

const (
	// keyTypeSchnorr spends a Schnorr pay-to-pubkey address: a qdagwallet wallet's P2PK address.
	keyTypeSchnorr keyType = "schnorr"
	// keyTypeECDSA spends an ECDSA pay-to-pubkey address: an ECDSA (create --ecdsa) wallet's P2PK address.
	keyTypeECDSA keyType = "ecdsa"
	// keyTypeMLDSA44 spends an ML-DSA-44 pay-to-pubkey-hash address: the wallet's mldsa44 address.
	keyTypeMLDSA44 keyType = "mldsa44"
	// keyTypeMLDSA65 and keyTypeMLDSA87 spend the wallet's addresses of the stronger ML-DSA levels.
	keyTypeMLDSA65 keyType = "mldsa65"
	keyTypeMLDSA87 keyType = "mldsa87"
)

// mldsaKeyTypes lists the ML-DSA key types by level.
var mldsaKeyTypes = map[mldsa.Level]keyType{
	mldsa.Level44: keyTypeMLDSA44,
	mldsa.Level65: keyTypeMLDSA65,
	mldsa.Level87: keyTypeMLDSA87,
}

// mldsaLevel returns the level of an ML-DSA key type, and false for a secp256k1 one.
func (k keyType) mldsaLevel() (mldsa.Level, bool) {
	for level, kind := range mldsaKeyTypes {
		if kind == k {
			return level, true
		}
	}
	return 0, false
}

// signer signs one input of a transaction that spends the run's address.
type signer interface {
	signatureScript(tx *externalapi.DomainTransaction, idx int, reused *consensushashing.SighashReusedValues) ([]byte, error)
}

type schnorrSigner struct{ keyPair *secp256k1.SchnorrKeyPair }

func (s schnorrSigner) signatureScript(tx *externalapi.DomainTransaction, idx int,
	reused *consensushashing.SighashReusedValues,
) ([]byte, error) {
	return txscript.SignatureScript(tx, idx, consensushashing.SigHashAll, s.keyPair, reused)
}

type ecdsaSigner struct{ privateKey *secp256k1.ECDSAPrivateKey }

func (s ecdsaSigner) signatureScript(tx *externalapi.DomainTransaction, idx int,
	reused *consensushashing.SighashReusedValues,
) ([]byte, error) {
	return txscript.SignatureScriptECDSA(tx, idx, consensushashing.SigHashAll, s.privateKey, reused)
}

type mldsaSigner struct{ privateKey mldsa.PrivateKey }

func (s mldsaSigner) signatureScript(tx *externalapi.DomainTransaction, idx int,
	reused *consensushashing.SighashReusedValues,
) ([]byte, error) {
	return txscript.SignatureScriptMLDSA(tx, idx, consensushashing.SigHashAll, s.privateKey, reused)
}

// runKeys is the one key this tool spends from and the addresses it pays to.
type runKeys struct {
	keyType      keyType
	signer       signer
	myAddress    util.Address
	myScript     *externalapi.ScriptPublicKey
	spendScripts []*externalapi.ScriptPublicKey
}

// keyLocation is where in the wallet a key is: keychain and index of a qdagwallet wallet's address
// (m/<keychain>/<index>), or the position of an imported key (keychain 0).
type keyLocation struct {
	keychain uint8
	index    uint32
}

func (l keyLocation) String() string {
	name := "receive"
	if l.keychain == libqdagwallet.InternalKeychain {
		name = "change"
	}
	return fmt.Sprintf("%s address index %d", name, l.index)
}

// wallet is a decrypted qdagwallet keys file, opened for the key types the run may spend.
type wallet struct {
	params *dagconfig.Params
	file   *keys.File
	// kinds are the key types whose addresses the run searches for coins. The first is the one
	// --address-index and an unfunded wallet use.
	kinds []keyType

	// mnemonic is set for a qdagwallet wallet, importedKeys for an imported one, in file order.
	mnemonic     string
	importedKeys []*bip32.ExtendedKey
}

// openWalletFromConfig reads the keys file and decrypts it, asking for the password if it was not given.
func openWalletFromConfig(cfg *configFlags) (*wallet, error) {
	params := cfg.NetParams()
	file, err := keys.ReadKeysFile(params, cfg.KeysFile)
	if err != nil {
		return nil, errors.Wrap(err, "reading the qdagwallet keys file (create one with qdagwallet create, "+
			"or name it with --keys-file)")
	}
	password := cfg.Password
	if password == "" {
		password = keys.GetPassword("Password for the qdagwallet keys file: ")
	}
	return openWallet(params, file, password, keyType(cfg.KeyType))
}

// openWallet decrypts the wallet for the requested key type. An empty requested type is the wallet's
// own secp256k1 scheme and, for a mnemonic wallet, every ML-DSA level as well: the search then spends
// whichever holds the most coins, so a wallet funded on its ML-DSA addresses needs no --key-type.
//
// The secp256k1 scheme has to be the wallet's: the same private key gives a Schnorr and an ECDSA
// address, but qdagwallet only watches the one its file says, so a run on the other would spend coins
// the wallet never shows. The ML-DSA levels have keys of their own, derived from the mnemonic, and every
// qdagwallet wallet has one of each at each index.
func openWallet(params *dagconfig.Params, file *keys.File, password string, requested keyType) (*wallet, error) {
	walletType := keyTypeSchnorr
	if file.ECDSA {
		walletType = keyTypeECDSA
	}
	auto := requested == ""
	if auto {
		requested = walletType
	}
	switch requested {
	case keyTypeSchnorr, keyTypeECDSA:
		if requested != walletType {
			return nil, errors.Errorf("this is a %s wallet: its addresses are %s ones, so --key-type must be %s, %s, %s or %s",
				walletType, walletType, walletType, keyTypeMLDSA44, keyTypeMLDSA65, keyTypeMLDSA87)
		}
	case keyTypeMLDSA44, keyTypeMLDSA65, keyTypeMLDSA87:
	default:
		return nil, errors.Errorf("unknown --key-type %q (expected %s, %s, %s, %s or %s)", requested,
			keyTypeSchnorr, keyTypeECDSA, keyTypeMLDSA44, keyTypeMLDSA65, keyTypeMLDSA87)
	}
	w := &wallet{params: params, file: file, kinds: []keyType{requested}}

	if file.IsImported() {
		// Imported wallets - a lone private key (import-private-key, which is how a genkeypair key
		// reaches qdagwallet) or keys from the web wallet - hold Schnorr keys.
		if requested != keyTypeSchnorr {
			return nil, errors.Errorf("an imported wallet holds Schnorr keys only, not %s", requested)
		}
		decrypted, err := file.DecryptImportedKeys(params, password)
		if err != nil {
			return nil, errors.Wrap(err, "decrypting the keys file (wrong password?)")
		}
		for i, importedKey := range file.ImportedKeys() {
			extendedKey, ok := decrypted[importedKey.ExtendedPublicKey]
			if !ok {
				return nil, errors.Errorf("imported key #%d did not decrypt", i+1)
			}
			w.importedKeys = append(w.importedKeys, extendedKey)
		}
		return w, nil
	}

	if len(file.ExtendedPublicKeys) != 1 || len(file.EncryptedMnemonics) != 1 {
		return nil, errors.New("multisig wallets are not supported: use a single-signer qdagwallet wallet")
	}
	mnemonics, err := file.DecryptMnemonics(password)
	if err != nil {
		return nil, errors.Wrap(err, "decrypting the keys file (wrong password?)")
	}
	masterPublicKey, err := libqdagwallet.MasterPublicKeyFromMnemonic(params, mnemonics[0], false)
	if err != nil {
		return nil, err
	}
	if masterPublicKey != file.ExtendedPublicKeys[0] {
		return nil, errors.Errorf("the keys file's mnemonic does not derive its public key; is it a %s wallet?",
			params.Name)
	}
	w.mnemonic = mnemonics[0]
	if auto {
		w.kinds = append(w.kinds, keyTypeMLDSA44, keyTypeMLDSA65, keyTypeMLDSA87)
	}
	return w, nil
}

// keysFromWallet returns the wallet's keys at receive address index.
func keysFromWallet(params *dagconfig.Params, file *keys.File, password string, requested keyType, index uint32,
) (*runKeys, error) {
	w, err := openWallet(params, file, password, requested)
	if err != nil {
		return nil, err
	}
	return w.keysAt(w.kinds[0], keyLocation{keychain: libqdagwallet.ExternalKeychain, index: index})
}

// keysAt returns the keys of the wallet's address of the given key type at location.
func (w *wallet) keysAt(kind keyType, location keyLocation) (*runKeys, error) {
	if w.importedKeys != nil {
		if location.keychain != libqdagwallet.ExternalKeychain || uint64(location.index) >= uint64(len(w.importedKeys)) {
			return nil, errors.Errorf("%s: the imported wallet has %d key(s)", location, len(w.importedKeys))
		}
		return secp256k1Keys(w.params, keyTypeSchnorr, w.importedKeys[location.index])
	}
	if level, isMLDSA := kind.mldsaLevel(); isMLDSA {
		return mldsaWalletKeys(level, w.params, w.file, w.mnemonic, location)
	}
	path := libqdagwallet.WalletAddressPath(false, 0, location.keychain, location.index)
	extendedKey, err := libqdagwallet.SingleSigPrivateKey(w.params, w.mnemonic, path)
	if err != nil {
		return nil, err
	}
	return secp256k1Keys(w.params, kind, extendedKey)
}

// defaultLocation is the address a run uses when the wallet holds no coins it can spend: the first
// receive address qdagwallet hands out (index 1, since new-address starts past the recorded last used
// index 0), or an imported wallet's first key.
func (w *wallet) defaultLocation() keyLocation {
	if w.importedKeys != nil {
		return keyLocation{}
	}
	return keyLocation{keychain: libqdagwallet.ExternalKeychain, index: 1}
}

// scanGap is how far past each key chain's recorded last used index the search for coins looks, as the
// wallet daemon's scan of far addresses does.
const scanGap = 100

// candidateAddress is one wallet address the run could spend, with the wallet's other address forms of
// the same key, which hold coins the run cannot spend.
type candidateAddress struct {
	kind       keyType
	location   keyLocation
	spendable  util.Address
	otherForms []util.Address
}

// candidates lists the wallet's addresses of the run's key types, as far as its daemon scans.
func (w *wallet) candidates() ([]candidateAddress, error) {
	var candidates []candidateAddress
	for _, kind := range w.kinds {
		kindCandidates, err := w.candidatesOf(kind)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, kindCandidates...)
	}
	return candidates, nil
}

// candidatesOf lists the wallet's addresses of one key type, as far as its daemon scans.
func (w *wallet) candidatesOf(kind keyType) ([]candidateAddress, error) {
	if w.importedKeys != nil {
		var candidates []candidateAddress
		for i, importedKey := range w.file.ImportedKeys() {
			forms, err := libqdagwallet.ImportedKeyAddresses(w.params, importedKey.ExtendedPublicKey)
			if err != nil {
				return nil, err
			}
			candidates = append(candidates, candidateAddress{
				kind:       kind,
				location:   keyLocation{index: uint32(i)},
				spendable:  forms[0],
				otherForms: forms[1:],
			})
		}
		return candidates, nil
	}

	var candidates []candidateAddress
	for _, keychain := range []uint8{libqdagwallet.ExternalKeychain, libqdagwallet.InternalKeychain} {
		lastUsed := w.file.LastUsedExternalIndex()
		if keychain == libqdagwallet.InternalKeychain {
			lastUsed = w.file.LastUsedInternalIndex()
		}
		count := uint32(min(uint64(lastUsed)+scanGap+1, keys.MLDSAAddressIndexLimit))

		if level, isMLDSA := kind.mldsaLevel(); isMLDSA {
			hashes, err := libqdagwallet.MLDSAPublicKeyHashes(level, w.mnemonic, keychain, 0, count, false)
			if err != nil {
				return nil, err
			}
			for index, hash := range hashes {
				p2pkh, err := libqdagwallet.MLDSAAddress(level, w.params, hash)
				if err != nil {
					return nil, err
				}
				p2sh, err := libqdagwallet.MLDSAScriptHashAddress(level, w.params, hash)
				if err != nil {
					return nil, err
				}
				candidates = append(candidates, candidateAddress{
					kind:       kind,
					location:   keyLocation{keychain: keychain, index: uint32(index)},
					spendable:  p2pkh,
					otherForms: []util.Address{p2sh},
				})
			}
			continue
		}

		for index := range count {
			path := libqdagwallet.WalletAddressPath(false, 0, keychain, index)
			// P2PK, P2PKH and P2SH-wrapped P2PKH, in that order.
			forms, err := libqdagwallet.WalletAddressesAtPath(w.params, w.file.ExtendedPublicKeys, 1, path,
				kind == keyTypeECDSA)
			if err != nil {
				return nil, err
			}
			candidates = append(candidates, candidateAddress{
				kind:       kind,
				location:   keyLocation{keychain: keychain, index: index},
				spendable:  forms[0],
				otherForms: forms[1:],
			})
		}
	}
	return candidates, nil
}

func mldsaWalletKeys(level mldsa.Level, params *dagconfig.Params, file *keys.File, mnemonic string, location keyLocation) (*runKeys, error) {
	publicKey, privateKey, err := libqdagwallet.MLDSAKeyFromMnemonic(level, mnemonic,
		libqdagwallet.MLDSADerivationPath(location.keychain, location.index), false)
	if err != nil {
		return nil, err
	}
	publicKeyHash := util.HashBlake2b(publicKey.Bytes())
	// A wallet created before the level's support has no key pool to check against; the key is derived
	// the same way generate-mldsa<level>-keys would.
	if poolHash, ok := file.MLDSAKeyPool(level).PublicKeyHash(location.keychain, location.index); ok &&
		!bytes.Equal(poolHash, publicKeyHash) {
		return nil, errors.Errorf("the %s key at %s does not match the keys file's key pool", level, location)
	}
	address, err := libqdagwallet.MLDSAAddress(level, params, publicKeyHash)
	if err != nil {
		return nil, err
	}
	return newRunKeys(mldsaKeyTypes[level], mldsaSigner{privateKey}, address)
}

func secp256k1Keys(params *dagconfig.Params, kind keyType, extendedKey *bip32.ExtendedKey) (*runKeys, error) {
	privateKey := extendedKey.PrivateKey()
	if kind == keyTypeECDSA {
		publicKey, err := privateKey.ECDSAPublicKey()
		if err != nil {
			return nil, err
		}
		serialized, err := publicKey.Serialize()
		if err != nil {
			return nil, err
		}
		address, err := util.NewAddressPublicKeyECDSA(serialized[:], params.Prefix)
		if err != nil {
			return nil, err
		}
		return newRunKeys(keyTypeECDSA, ecdsaSigner{privateKey}, address)
	}

	keyPair, err := privateKey.ToSchnorr()
	if err != nil {
		return nil, err
	}
	publicKey, err := keyPair.SchnorrPublicKey()
	if err != nil {
		return nil, err
	}
	serialized, err := publicKey.Serialize()
	if err != nil {
		return nil, err
	}
	address, err := util.NewAddressPublicKey(serialized[:], params.Prefix)
	if err != nil {
		return nil, err
	}
	return newRunKeys(keyTypeSchnorr, schnorrSigner{keyPair}, address)
}

func newRunKeys(kind keyType, s signer, address util.Address) (*runKeys, error) {
	script, err := txscript.PayToAddrScript(address)
	if err != nil {
		return nil, err
	}
	return &runKeys{
		keyType:      kind,
		signer:       s,
		myAddress:    address,
		myScript:     script,
		spendScripts: []*externalapi.ScriptPublicKey{script},
	}, nil
}

// setSpendAddresses makes the given addresses the payment destinations. Without any, the key pays
// itself, which recycles the coins.
func (k *runKeys) setSpendAddresses(prefix util.Bech32Prefix, spendAddresses []string) error {
	if len(spendAddresses) == 0 {
		return nil
	}
	scripts := make([]*externalapi.ScriptPublicKey, 0, len(spendAddresses))
	for _, rawSpendAddress := range spendAddresses {
		spendAddress, err := util.DecodeAddress(rawSpendAddress, prefix)
		if err != nil {
			return errors.Wrapf(err, "spend address %s is not a %s address", rawSpendAddress, prefix)
		}
		script, err := txscript.PayToAddrScript(spendAddress)
		if err != nil {
			return err
		}
		scripts = append(scripts, script)
	}
	k.spendScripts = scripts
	return nil
}
