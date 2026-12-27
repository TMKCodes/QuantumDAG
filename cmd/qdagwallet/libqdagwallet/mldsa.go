package libqdagwallet

import (
	"bytes"
	"fmt"
	"slices"

	"github.com/pkg/errors"
	"github.com/tyler-smith/go-bip39"
	"golang.org/x/crypto/blake2b"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/util"
)

// MLDSASignatureWithPublicKeySize is the size of the PubKeySignaturePair.Signature this wallet
// stores for an ML-DSA input of level: the signature with its sighash type byte, followed by the
// public key.
//
// A secp256k1 input's public key is re-derived from the pair's extended public key when the
// transaction is extracted. An ML-DSA key cannot be derived from an extended public key at all,
// so the signer - the only party holding the mnemonic - appends it here instead.
func MLDSASignatureWithPublicKeySize(level mldsa.Level) int {
	return level.SignatureSize() + 1 + level.PublicKeySize()
}

// DefaultMLDSAKeyPoolSize is how many public key hashes of each ML-DSA level a new wallet precomputes
// per key chain. See MLDSAPublicKeyHashes for why they are precomputed at all.
const DefaultMLDSAKeyPoolSize = 500

// mldsaDomain returns the string that separates the key seeds of one ML-DSA level from every other use
// of the BIP39 seed. A mnemonic's multisig cosigner keys have their own string, so the same mnemonic
// used both ways never puts one ML-DSA key behind two kinds of address. The strings decide every key of
// every wallet and must never change.
func mldsaDomain(level mldsa.Level, multisig bool) string {
	if multisig {
		return fmt.Sprintf("QuantumDAGMLDSA%dMultiSigKeySeed", level.Number())
	}
	return fmt.Sprintf("QuantumDAGMLDSA%dKeySeed", level.Number())
}

// mldsaKeyFromBIP39Seed derives the ML-DSA key at derivationPath ("m/<keychain>/<index>", the
// same path the wallet uses for that address index) from a BIP39 seed.
//
// The derivation deliberately never passes through secp256k1. Deriving the ML-DSA seed from a BIP32
// private key would be simpler, but a BIP32 private key is recoverable by anyone who can break
// secp256k1 on its public counterpart - and the extended public key, and every P2PK address, publish
// that counterpart. A quantum attacker would then derive the ML-DSA key too, which is the one thing
// this key exists to prevent. The BIP39 seed is a PBKDF2 output of the mnemonic and is not
// recoverable from any public key, so a keyed BLAKE2b over it is hash-only end to end.
func mldsaKeyFromBIP39Seed(level mldsa.Level, bip39Seed []byte, derivationPath string, multisig bool) (mldsa.PublicKey, mldsa.PrivateKey, error) {
	hasher, err := blake2b.New256(bip39Seed)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "failed to key the %s seed derivation", level)
	}
	_, _ = hasher.Write([]byte(mldsaDomain(level, multisig)))
	_, _ = hasher.Write([]byte{0})
	_, _ = hasher.Write([]byte(derivationPath))

	var seed [mldsa.SeedSize]byte
	copy(seed[:], hasher.Sum(nil))
	return mldsa.NewKeyFromSeed(level, &seed)
}

func mldsaBIP39Seed(mnemonic string) []byte {
	return bip39.NewSeed(mnemonic, "")
}

// MLDSADerivationPath returns the derivation path of the ML-DSA key at index in keychain. It is
// the same path format the daemon uses for single-sig addresses.
func MLDSADerivationPath(keychain uint8, index uint32) string {
	return fmt.Sprintf("m/%d/%d", keychain, index)
}

// MLDSAKeyFromMnemonic returns the ML-DSA key pair at derivationPath for mnemonic. multisig
// selects the mnemonic's multisig cosigner keys rather than its single-sig keys.
func MLDSAKeyFromMnemonic(level mldsa.Level, mnemonic string, derivationPath string, multisig bool) (mldsa.PublicKey, mldsa.PrivateKey, error) {
	return mldsaKeyFromBIP39Seed(level, mldsaBIP39Seed(mnemonic), derivationPath, multisig)
}

// MLDSACheckOwnership checks that the single-sig key at derivationPath owns publicKeyHash
// and can sign and verify a local test message. No transaction is signed or sent.
func MLDSACheckOwnership(level mldsa.Level, mnemonic, derivationPath string, publicKeyHash []byte) error {
	publicKey, privateKey, err := MLDSAKeyFromMnemonic(level, mnemonic, derivationPath, false)
	if err != nil {
		return err
	}
	if !bytes.Equal(util.HashBlake2b(publicKey.Bytes()), publicKeyHash) {
		return errors.Errorf("the mnemonic's %s key does not match the address hash", level)
	}
	message := []byte("qdagwallet protect ownership check")
	signature, err := mldsa.Sign(privateKey, message)
	if err != nil {
		return errors.Wrapf(err, "%s ownership signing failed", level)
	}
	if !mldsa.Verify(publicKey, message, signature) {
		return errors.Errorf("%s ownership signature did not verify", level)
	}
	return nil
}

// MLDSAPublicKeyHashes returns the BLAKE2b-256 hashes of the ML-DSA public keys at indexes
// [start, start+count) of keychain - exactly the 32 bytes an ML-DSA P2PKH address encodes.
//
// These exist because the wallet daemon is watch-only: it creates and scans addresses from extended
// public keys, without the password. That works for secp256k1 because BIP32 derives child public
// keys publicly, but there is no public derivation for ML-DSA - its public keys can only be
// computed from the mnemonic. So they are computed once, while the mnemonic is available, and only
// their hashes are stored for the daemon. The hashes are no more sensitive than the addresses.
//
// multisig selects the mnemonic's multisig cosigner keys, which is what a cosigner exports to the
// others (see MLDSAMultiSigAddress).
func MLDSAPublicKeyHashes(level mldsa.Level, mnemonic string, keychain uint8, start, count uint32, multisig bool) ([][]byte, error) {
	bip39Seed := mldsaBIP39Seed(mnemonic)
	hashes := make([][]byte, 0, count)
	for index := start; index < start+count; index++ {
		publicKey, _, err := mldsaKeyFromBIP39Seed(level, bip39Seed, MLDSADerivationPath(keychain, index), multisig)
		if err != nil {
			return nil, err
		}
		hashes = append(hashes, util.HashBlake2b(publicKey.Bytes()))
	}
	return hashes, nil
}

// MLDSAAddressForm selects how a single-sig ML-DSA key locks an output. The same key at the same
// derivation path is behind both, so a wallet holding the key can spend either.
//
// There is deliberately no pay-to-pubkey form: see util.AddressPublicKeyHashMLDSA44.
type MLDSAAddressForm uint8

const (
	// MLDSAAddressFormP2PKH is OP_DUP OP_BLAKE2B <hash> OP_EQUALVERIFY OP_CHECKSIGMLDSA<level>, the default.
	MLDSAAddressFormP2PKH MLDSAAddressForm = iota
	// MLDSAAddressFormP2SH is pay-to-script-hash of the P2PKH script, as the wallet's Schnorr and
	// ECDSA single-sig P2SH addresses wrap theirs.
	MLDSAAddressFormP2SH
)

func (form MLDSAAddressForm) String() string {
	switch form {
	case MLDSAAddressFormP2PKH:
		return "P2PKH"
	case MLDSAAddressFormP2SH:
		return "P2SH"
	default:
		return fmt.Sprintf("MLDSAAddressForm(%d)", uint8(form))
	}
}

// MLDSAAddress returns the ML-DSA P2PKH address for a public key hash from MLDSAPublicKeyHashes.
func MLDSAAddress(level mldsa.Level, params *dagconfig.Params, publicKeyHash []byte) (util.Address, error) {
	switch level {
	case mldsa.Level44:
		return util.NewAddressPublicKeyHashMLDSA44FromHash(publicKeyHash, params.Prefix)
	case mldsa.Level65:
		return util.NewAddressPublicKeyHashMLDSA65FromHash(publicKeyHash, params.Prefix)
	case mldsa.Level87:
		return util.NewAddressPublicKeyHashMLDSA87FromHash(publicKeyHash, params.Prefix)
	default:
		return nil, errors.Errorf("unknown ML-DSA level %s", level)
	}
}

// MLDSAAddressLevel returns the level of an ML-DSA P2PKH address, and false for any other address. A
// P2SH address does not say what is behind it.
func MLDSAAddressLevel(address util.Address) (level mldsa.Level, isMLDSA bool) {
	switch address.(type) {
	case *util.AddressPublicKeyHashMLDSA44:
		return mldsa.Level44, true
	case *util.AddressPublicKeyHashMLDSA65:
		return mldsa.Level65, true
	case *util.AddressPublicKeyHashMLDSA87:
		return mldsa.Level87, true
	default:
		return 0, false
	}
}

// MLDSASingleSigRedeemScript returns the redeem script of a single-sig ML-DSA P2SH address: the
// P2PKH script of publicKeyHash.
func MLDSASingleSigRedeemScript(level mldsa.Level, publicKeyHash []byte) ([]byte, error) {
	// The network prefix is not part of the script, so any network's parameters do.
	address, err := MLDSAAddress(level, &dagconfig.MainnetParams, publicKeyHash)
	if err != nil {
		return nil, err
	}
	scriptPublicKey, err := txscript.PayToAddrScript(address)
	if err != nil {
		return nil, err
	}
	return scriptPublicKey.Script, nil
}

// MLDSAScriptHashAddress returns the single-sig ML-DSA P2SH address for a public key hash from
// MLDSAPublicKeyHashes.
func MLDSAScriptHashAddress(level mldsa.Level, params *dagconfig.Params, publicKeyHash []byte) (util.Address, error) {
	redeemScript, err := MLDSASingleSigRedeemScript(level, publicKeyHash)
	if err != nil {
		return nil, err
	}
	return util.NewAddressScriptHash(redeemScript, params.Prefix)
}

// SupportsMLDSAMultisig reports whether the wallet's key count and signature
// threshold fit the ML-DSA multisig script limits.
func SupportsMLDSAMultisig(keyCount int, minimumSignatures uint32) bool {
	return keyCount >= 2 && keyCount <= txscript.MaxMLDSAMultiSigKeys &&
		minimumSignatures >= 1 && minimumSignatures <= txscript.MaxMLDSAMultiSigSignatures
}

// MLDSAMultiSigRedeemScript returns the redeem script of an ML-DSA multisig address.
// cosignerPublicKeyHashes maps each cosigner's master extended public key to its ML-DSA public
// key hash at the address's path; the keys enter the script in extended public key order, the same
// order CreateUnsignedTransaction gives the input's PubKeySignaturePairs, so a signer's pair index is
// its key's position in the script.
func MLDSAMultiSigRedeemScript(level mldsa.Level, cosignerPublicKeyHashes map[string][]byte, minimumSignatures uint32) ([]byte, error) {
	extendedPublicKeys := make([]string, 0, len(cosignerPublicKeyHashes))
	for extendedPublicKey := range cosignerPublicKeyHashes {
		extendedPublicKeys = append(extendedPublicKeys, extendedPublicKey)
	}
	slices.Sort(extendedPublicKeys)

	publicKeyHashes := make([][]byte, len(extendedPublicKeys))
	for i, extendedPublicKey := range extendedPublicKeys {
		publicKeyHashes[i] = cosignerPublicKeyHashes[extendedPublicKey]
	}
	minimumSignaturesInt, err := checkedUint32ToInt(minimumSignatures)
	if err != nil {
		return nil, err
	}
	return txscript.MultiSigMLDSARedeemScript(level, publicKeyHashes, minimumSignaturesInt)
}

// MLDSAMultiSigAddress returns the pay-to-script-hash address of an ML-DSA multisig redeem script.
func MLDSAMultiSigAddress(params *dagconfig.Params, redeemScript []byte) (util.Address, error) {
	return util.NewAddressScriptHash(redeemScript, params.Prefix)
}

// MLDSAActive reports whether ML-DSA spends are consensus-valid at virtualDAAScore on the
// network described by params. They are on every network from genesis.
func MLDSAActive(params *dagconfig.Params, virtualDAAScore uint64) bool {
	return true
}
