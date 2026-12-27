package keys

import (
	"bufio"
	"crypto/cipher"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gofrs/flock"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/utils"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/util"
	"github.com/pkg/errors"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
)

var defaultAppDir = util.AppDir("qdagwallet", false)

// LastVersion is the most up to date file format version
const LastVersion = 1

func defaultKeysFile(netParams *dagconfig.Params) string {
	return filepath.Join(defaultAppDir, netParams.Name, "keys.json")
}

type encryptedPrivateKeyJSON struct {
	Cipher string `json:"cipher"`
	Salt   string `json:"salt"`
}

type keysFileJSON struct {
	Version               uint32                     `json:"version"`
	NumThreads            uint8                      `json:"numThreads,omitempty"` // This field is ignored for versions different from 0. See more details at the function `numThreads`.
	EncryptedPrivateKeys  []*encryptedPrivateKeyJSON `json:"encryptedMnemonics"`
	ExtendedPublicKeys    []string                   `json:"publicKeys"`
	MinimumSignatures     uint32                     `json:"minimumSignatures"`
	CosignerIndex         uint32                     `json:"cosignerIndex"`
	LastUsedExternalIndex uint32                     `json:"lastUsedExternalIndex"`
	LastUsedInternalIndex uint32                     `json:"lastUsedInternalIndex"`
	ECDSA                 bool                       `json:"ecdsa"`
	// Imported is left out of a qdagwallet wallet's file, so such a file is written exactly as before
	// imported wallets existed. Older qdagwallet versions reject an imported wallet's file.
	Imported         *importJSON        `json:"imported,omitempty"`
	MLDSA44          *mldsaKeyPoolJSON  `json:"mldsa44,omitempty"`
	MLDSA44Cosigners mldsaCosignersJSON `json:"mldsa44Cosigners,omitempty"`
	// A wallet without keys of the stronger levels writes the file as before they existed. Older
	// qdagwallet versions reject a file that has them.
	MLDSA65          *mldsaKeyPoolJSON  `json:"mldsa65,omitempty"`
	MLDSA65Cosigners mldsaCosignersJSON `json:"mldsa65Cosigners,omitempty"`
	MLDSA87          *mldsaKeyPoolJSON  `json:"mldsa87,omitempty"`
	MLDSA87Cosigners mldsaCosignersJSON `json:"mldsa87Cosigners,omitempty"`
}

// mldsaCosignersJSON maps a cosigner's master extended public key to its key pool of one ML-DSA level.
type mldsaCosignersJSON map[string]*mldsaKeyPoolJSON

type mldsaKeyPoolJSON struct {
	ExternalPublicKeyHashes []string `json:"externalPublicKeyHashes"`
	InternalPublicKeyHashes []string `json:"internalPublicKeyHashes"`
}

// MLDSAKeyPool holds the hashes of one mnemonic's public keys of one ML-DSA level, indexed by
// address index, one list per key chain. See libqdagwallet.MLDSAPublicKeyHashes for why the wallet
// stores these rather than deriving them.
type MLDSAKeyPool struct {
	ExternalPublicKeyHashes [][]byte
	InternalPublicKeyHashes [][]byte
}

// PublicKeyHash returns the public key hash at index of keychain, and false when the pool
// does not reach that far.
func (p *MLDSAKeyPool) PublicKeyHash(keychain uint8, index uint32) ([]byte, bool) {
	if p == nil {
		return nil, false
	}
	hashes := p.ExternalPublicKeyHashes
	if keychain == libqdagwallet.InternalKeychain {
		hashes = p.InternalPublicKeyHashes
	}
	if uint64(index) >= uint64(len(hashes)) {
		return nil, false
	}
	return hashes[index], true
}

// OwnsAddressAt reports whether a single-sig wallet with this file's keys derives address at path, as the daemon
// labels its coins ("m/<keychain>/<index>", keychain 0 or 1): in one of the three secp256k1 forms, or as an ML-DSA address of
// a key pool. It reads public data only and checks one path, so it also works for an index the keys file does
// not record as used, such as receive index 0 or a change index after a restore.
func (d *File) OwnsAddressAt(params *dagconfig.Params, path, address string) (bool, error) {
	var keychain uint8
	var index uint32
	if _, err := fmt.Sscanf(path, "m/%d/%d", &keychain, &index); err != nil ||
		path != fmt.Sprintf("m/%d/%d", keychain, index) || len(d.ExtendedPublicKeys) != 1 ||
		(keychain != libqdagwallet.ExternalKeychain && keychain != libqdagwallet.InternalKeychain) {
		return false, nil
	}
	candidates, err := libqdagwallet.WalletAddressesAtPath(params, d.ExtendedPublicKeys, d.MinimumSignatures, path, d.ECDSA)
	if err != nil {
		return false, err
	}
	for _, level := range mldsa.Levels {
		hash, ok := d.MLDSAKeyPool(level).PublicKeyHash(keychain, index)
		if !ok {
			continue
		}
		for _, form := range []func(mldsa.Level, *dagconfig.Params, []byte) (util.Address, error){
			libqdagwallet.MLDSAAddress, libqdagwallet.MLDSAScriptHashAddress,
		} {
			candidate, err := form(level, params, hash)
			if err != nil {
				return false, err
			}
			candidates = append(candidates, candidate)
		}
	}
	for _, candidate := range candidates {
		if candidate.String() == address {
			return true, nil
		}
	}
	return false, nil
}

// Size returns the number of indexes the pool covers on both key chains.
func (p *MLDSAKeyPool) Size() uint32 {
	if p == nil {
		return 0
	}
	return uint32(min(len(p.ExternalPublicKeyHashes), len(p.InternalPublicKeyHashes)))
}

// MLDSAAddressIndexLimit is the exclusive upper bound on the wallet's address indexes.
// The wallet's public address derivation and scans stop before the BIP32 hardened range.
const MLDSAAddressIndexLimit = 1 << 31

// DefaultMLDSAKeyCount returns the exclusive end of a default pool. A wallet with recorded
// use gets up to DefaultMLDSAKeyPoolSize future indexes. Without recorded use it gets the
// same pool size as a new wallet. limited reports whether the address index limit cuts into
// the future indexes.
func (d *File) DefaultMLDSAKeyCount() (count uint32, limited bool) {
	highestUsedIndex := uint32(0)
	for _, lastUsedIndex := range []uint32{d.lastUsedExternalIndex, d.lastUsedInternalIndex} {
		if lastUsedIndex < MLDSAAddressIndexLimit {
			highestUsedIndex = max(highestUsedIndex, lastUsedIndex)
		}
	}
	if highestUsedIndex == 0 {
		return libqdagwallet.DefaultMLDSAKeyPoolSize, false
	}
	end := highestUsedIndex + 1 + libqdagwallet.DefaultMLDSAKeyPoolSize
	return min(end, MLDSAAddressIndexLimit), end > MLDSAAddressIndexLimit
}

// NewMLDSAKeyPool computes the key pool of level for indexes [0, size) of both key chains.
// multisig selects the mnemonic's multisig cosigner keys.
func NewMLDSAKeyPool(level mldsa.Level, mnemonic string, size uint32, multisig bool) (*MLDSAKeyPool, error) {
	return (&MLDSAKeyPool{}).Extend(level, mnemonic, size, multisig)
}

// Extend returns a pool with at least size hashes on each chain, deriving only missing
// suffixes. It preserves hashes already held, including on a longer chain.
func (p *MLDSAKeyPool) Extend(level mldsa.Level, mnemonic string, size uint32, multisig bool) (*MLDSAKeyPool, error) {
	if size > MLDSAAddressIndexLimit || uint64(size) > uint64(math.MaxInt) {
		return nil, errors.Errorf("%s key count %d exceeds the supported address range", level, size)
	}
	if p == nil {
		p = &MLDSAKeyPool{}
	}
	extend := func(existing [][]byte, chain uint8) ([][]byte, error) {
		if len(existing) >= int(size) {
			return existing, nil
		}
		start := uint32(len(existing))
		suffix, err := libqdagwallet.MLDSAPublicKeyHashes(level, mnemonic, chain, start, size-start, multisig)
		if err != nil || start == 0 {
			return suffix, err
		}
		return append(existing, suffix...), nil
	}
	external, err := extend(p.ExternalPublicKeyHashes, libqdagwallet.ExternalKeychain)
	if err != nil {
		return nil, err
	}
	internal, err := extend(p.InternalPublicKeyHashes, libqdagwallet.InternalKeychain)
	if err != nil {
		return nil, err
	}
	return &MLDSAKeyPool{ExternalPublicKeyHashes: external, InternalPublicKeyHashes: internal}, nil
}

// Rebuild derives both chains of a local pool from the mnemonic, covering
// size indexes or the stored range of a chain if that is longer.
// matches reports whether the stored hashes equal the derived ones.
// multisig selects the mnemonic's multisig cosigner keys.
func (p *MLDSAKeyPool) Rebuild(level mldsa.Level, mnemonic string, size uint32, multisig bool) (rebuilt *MLDSAKeyPool, matches bool, err error) {
	if p == nil {
		rebuilt, err = NewMLDSAKeyPool(level, mnemonic, size, multisig)
		return rebuilt, err == nil, err
	}
	derive := func(chain uint8, existing [][]byte) ([][]byte, error) {
		count := max(uint64(size), uint64(len(existing)))
		if count > MLDSAAddressIndexLimit || count > uint64(math.MaxInt) {
			return nil, errors.Errorf("%s key count %d exceeds the supported address range", level, count)
		}
		return libqdagwallet.MLDSAPublicKeyHashes(level, mnemonic, chain, 0, uint32(count), multisig)
	}
	receive, err := derive(libqdagwallet.ExternalKeychain, p.ExternalPublicKeyHashes)
	if err != nil {
		return nil, false, err
	}
	change, err := derive(libqdagwallet.InternalKeychain, p.InternalPublicKeyHashes)
	if err != nil {
		return nil, false, err
	}
	rebuilt = &MLDSAKeyPool{ExternalPublicKeyHashes: receive, InternalPublicKeyHashes: change}
	return rebuilt, p.agreesWith(rebuilt), nil
}

// MLDSAMultiSigPublicKeyHashes returns every cosigner's public key hash of level at index of keychain,
// keyed by the cosigner's extended public key, or an error naming the first cosigner whose keys have
// not been imported or do not reach that far.
func (d *File) MLDSAMultiSigPublicKeyHashes(level mldsa.Level, keychain uint8, index uint32) (map[string][]byte, error) {
	cosigners := d.MLDSACosigners(level)
	hashes := make(map[string][]byte, len(d.ExtendedPublicKeys))
	for _, extendedPublicKey := range d.ExtendedPublicKeys {
		pool, ok := cosigners[extendedPublicKey]
		if !ok {
			return nil, errors.Errorf("the %s keys of cosigner %s have not been imported", level, extendedPublicKey)
		}
		hash, ok := pool.PublicKeyHash(keychain, index)
		if !ok {
			return nil, errors.Errorf("the %s keys of cosigner %s cover indexes below %d only, and index %d was requested",
				level, extendedPublicKey, pool.Size(), index)
		}
		hashes[extendedPublicKey] = hash
	}
	return hashes, nil
}

func mldsaCosignersToJSON(cosigners map[string]*MLDSAKeyPool) mldsaCosignersJSON {
	if len(cosigners) == 0 {
		return nil
	}
	cosignersJSON := make(mldsaCosignersJSON, len(cosigners))
	for extendedPublicKey, pool := range cosigners {
		cosignersJSON[extendedPublicKey] = pool.toJSON()
	}
	return cosignersJSON
}

func mldsaCosignersFromJSON(cosignersJSON mldsaCosignersJSON) (map[string]*MLDSAKeyPool, error) {
	if len(cosignersJSON) == 0 {
		return nil, nil
	}
	cosigners := make(map[string]*MLDSAKeyPool, len(cosignersJSON))
	for extendedPublicKey, poolJSON := range cosignersJSON {
		pool, err := mldsaKeyPoolFromJSON(poolJSON)
		if err != nil {
			return nil, errors.Wrap(err, "invalid ML-DSA cosigner key pool")
		}
		if pool == nil {
			return nil, errors.New("empty ML-DSA cosigner key pool")
		}
		cosigners[extendedPublicKey] = pool
	}
	return cosigners, nil
}

func (p *MLDSAKeyPool) toJSON() *mldsaKeyPoolJSON {
	if p == nil {
		return nil
	}
	encode := func(hashes [][]byte) []string {
		encoded := make([]string, len(hashes))
		for i, hash := range hashes {
			encoded[i] = hex.EncodeToString(hash)
		}
		return encoded
	}
	return &mldsaKeyPoolJSON{
		ExternalPublicKeyHashes: encode(p.ExternalPublicKeyHashes),
		InternalPublicKeyHashes: encode(p.InternalPublicKeyHashes),
	}
}

func mldsaKeyPoolFromJSON(poolJSON *mldsaKeyPoolJSON) (*MLDSAKeyPool, error) {
	if poolJSON == nil {
		return nil, nil
	}
	decode := func(encoded []string) ([][]byte, error) {
		hashes := make([][]byte, len(encoded))
		for i, hashHex := range encoded {
			hash, err := hex.DecodeString(hashHex)
			if err != nil {
				return nil, err
			}
			if len(hash) != 32 {
				return nil, errors.Errorf("ML-DSA public key hash #%d is %d bytes, expected 32", i, len(hash))
			}
			hashes[i] = hash
		}
		return hashes, nil
	}
	external, err := decode(poolJSON.ExternalPublicKeyHashes)
	if err != nil {
		return nil, err
	}
	internal, err := decode(poolJSON.InternalPublicKeyHashes)
	if err != nil {
		return nil, err
	}
	return &MLDSAKeyPool{ExternalPublicKeyHashes: external, InternalPublicKeyHashes: internal}, nil
}

// EncryptedMnemonic represents an encrypted mnemonic
type EncryptedMnemonic struct {
	cipher []byte
	salt   []byte
}

// File holds all the data related to the wallet keys
type File struct {
	Version               uint32
	NumThreads            uint8 // This field is ignored for versions different than 0
	EncryptedMnemonics    []*EncryptedMnemonic
	ExtendedPublicKeys    []string
	MinimumSignatures     uint32
	CosignerIndex         uint32
	lastUsedExternalIndex uint32
	lastUsedInternalIndex uint32
	ECDSA                 bool
	Imported              *Import // Set for an imported wallet, which then has no mnemonics or extended public keys
	// MLDSA44 is nil for multisig wallets and for wallets created before ML-DSA-44 support; see
	// the generate-mldsa44-keys command.
	MLDSA44 *MLDSAKeyPool
	// MLDSA44Cosigners holds a multisig wallet's ML-DSA-44 key pools, one per cosigner, keyed by the
	// cosigner's entry in ExtendedPublicKeys. The wallet's own are generated from its mnemonics; the
	// others are imported from the cosigners (export-mldsa44-keys / import-mldsa44-keys), because
	// ML-DSA-44 keys cannot be derived from an extended public key.
	MLDSA44Cosigners map[string]*MLDSAKeyPool
	// The same for the stronger ML-DSA levels, generated by their own commands in an older wallet. See MLDSAKeyPool and MLDSACosigners for access by level.
	MLDSA65, MLDSA87                   *MLDSAKeyPool
	MLDSA65Cosigners, MLDSA87Cosigners map[string]*MLDSAKeyPool

	path string
}

func (d *File) mldsaFields(level mldsa.Level) (pool **MLDSAKeyPool, cosigners *map[string]*MLDSAKeyPool) {
	switch level {
	case mldsa.Level65:
		return &d.MLDSA65, &d.MLDSA65Cosigners
	case mldsa.Level87:
		return &d.MLDSA87, &d.MLDSA87Cosigners
	default:
		return &d.MLDSA44, &d.MLDSA44Cosigners
	}
}

// MLDSAKeyPool returns a single-sig wallet's key pool of level, or nil if it has none.
func (d *File) MLDSAKeyPool(level mldsa.Level) *MLDSAKeyPool {
	pool, _ := d.mldsaFields(level)
	return *pool
}

// SetMLDSAKeyPool replaces a single-sig wallet's key pool of level.
func (d *File) SetMLDSAKeyPool(level mldsa.Level, newPool *MLDSAKeyPool) {
	pool, _ := d.mldsaFields(level)
	*pool = newPool
}

// MLDSACosigners returns a multisig wallet's key pools of level by extended public key, or nil if it
// has none.
func (d *File) MLDSACosigners(level mldsa.Level) map[string]*MLDSAKeyPool {
	_, cosigners := d.mldsaFields(level)
	return *cosigners
}

// SetMLDSACosigners replaces a multisig wallet's key pools of level.
func (d *File) SetMLDSACosigners(level mldsa.Level, newCosigners map[string]*MLDSAKeyPool) {
	_, cosigners := d.mldsaFields(level)
	*cosigners = newCosigners
}

// SetMLDSAKeys stores the pools CreateMnemonics or ImportMnemonics returned in a new wallet's file: as
// the cosigner pools of a multisig wallet, or as the pools of a single-sig wallet's only key.
func (d *File) SetMLDSAKeys(pools MLDSAKeyPools, isMultisig bool) {
	for level, levelPools := range pools {
		if isMultisig {
			d.SetMLDSACosigners(level, levelPools)
			continue
		}
		for _, pool := range levelPools {
			d.SetMLDSAKeyPool(level, pool)
		}
	}
}

// KnownLocalCosignerKeys returns the mnemonic-backed extended public keys when
// they can be identified without decrypting. CosignerIndex records the first
// local key's position in sorted order, even if a daemon reordered the file.
func (d *File) KnownLocalCosignerKeys() ([]string, bool) {
	switch n := len(d.EncryptedMnemonics); {
	case n == 0:
		return nil, true
	case n == len(d.ExtendedPublicKeys):
		return d.ExtendedPublicKeys, true
	case n == 1 && uint64(d.CosignerIndex) < uint64(len(d.ExtendedPublicKeys)):
		sortedKeys := slices.Sorted(slices.Values(d.ExtendedPublicKeys))
		return sortedKeys[d.CosignerIndex : d.CosignerIndex+1], true
	default:
		return nil, false
	}
}

func (d *File) toJSON() *keysFileJSON {
	encryptedPrivateKeysJSON := make([]*encryptedPrivateKeyJSON, len(d.EncryptedMnemonics))
	for i, encryptedPrivateKey := range d.EncryptedMnemonics {
		encryptedPrivateKeysJSON[i] = &encryptedPrivateKeyJSON{
			Cipher: hex.EncodeToString(encryptedPrivateKey.cipher),
			Salt:   hex.EncodeToString(encryptedPrivateKey.salt),
		}
	}

	return &keysFileJSON{
		Version:               d.Version,
		NumThreads:            d.NumThreads,
		EncryptedPrivateKeys:  encryptedPrivateKeysJSON,
		ExtendedPublicKeys:    d.ExtendedPublicKeys,
		MinimumSignatures:     d.MinimumSignatures,
		ECDSA:                 d.ECDSA,
		CosignerIndex:         d.CosignerIndex,
		LastUsedExternalIndex: d.lastUsedExternalIndex,
		LastUsedInternalIndex: d.lastUsedInternalIndex,
		Imported:              importToJSON(d.Imported),
		MLDSA44:               d.MLDSA44.toJSON(),
		MLDSA44Cosigners:      mldsaCosignersToJSON(d.MLDSA44Cosigners),
		MLDSA65:               d.MLDSA65.toJSON(),
		MLDSA65Cosigners:      mldsaCosignersToJSON(d.MLDSA65Cosigners),
		MLDSA87:               d.MLDSA87.toJSON(),
		MLDSA87Cosigners:      mldsaCosignersToJSON(d.MLDSA87Cosigners),
	}
}

// NewFileFromMnemonic generates a new File from the given mnemonic string
func NewFileFromMnemonic(params *dagconfig.Params, mnemonic string, password string) (*File, error) {
	encryptedMnemonics, extendedPublicKeys, mldsaKeyPools, err := encryptedMnemonicExtendedPublicKeyPairs(params, []string{mnemonic}, password, false)
	if err != nil {
		return nil, err
	}
	file := &File{
		Version:            LastVersion,
		NumThreads:         defaultNumThreads,
		EncryptedMnemonics: encryptedMnemonics,
		ExtendedPublicKeys: extendedPublicKeys,
		MinimumSignatures:  1,
		ECDSA:              false,
	}
	file.SetMLDSAKeys(mldsaKeyPools, false)
	return file, nil
}

func (d *File) fromJSON(fileJSON *keysFileJSON) error {
	d.Version = fileJSON.Version
	d.NumThreads = fileJSON.NumThreads
	d.MinimumSignatures = fileJSON.MinimumSignatures
	d.ECDSA = fileJSON.ECDSA
	d.ExtendedPublicKeys = fileJSON.ExtendedPublicKeys
	d.CosignerIndex = fileJSON.CosignerIndex
	d.lastUsedExternalIndex = fileJSON.LastUsedExternalIndex
	d.lastUsedInternalIndex = fileJSON.LastUsedInternalIndex

	imported, err := importFromJSON(fileJSON.Imported)
	if err != nil {
		return err
	}
	if imported != nil && (len(fileJSON.EncryptedPrivateKeys) > 0 || len(fileJSON.ExtendedPublicKeys) > 0) {
		return errors.New("the keys file holds both an imported wallet and qdagwallet keys; " +
			"a keys file holds one wallet")
	}
	d.Imported = imported
	for _, stored := range []struct {
		level     mldsa.Level
		pool      *mldsaKeyPoolJSON
		cosigners mldsaCosignersJSON
	}{
		{mldsa.Level44, fileJSON.MLDSA44, fileJSON.MLDSA44Cosigners},
		{mldsa.Level65, fileJSON.MLDSA65, fileJSON.MLDSA65Cosigners},
		{mldsa.Level87, fileJSON.MLDSA87, fileJSON.MLDSA87Cosigners},
	} {
		pool, err := mldsaKeyPoolFromJSON(stored.pool)
		if err != nil {
			return errors.Wrapf(err, "%s key pool", stored.level)
		}
		d.SetMLDSAKeyPool(stored.level, pool)

		cosigners, err := mldsaCosignersFromJSON(stored.cosigners)
		if err != nil {
			return errors.Wrapf(err, "%s cosigners", stored.level)
		}
		d.SetMLDSACosigners(stored.level, cosigners)
	}

	d.EncryptedMnemonics = make([]*EncryptedMnemonic, len(fileJSON.EncryptedPrivateKeys))
	for i, encryptedPrivateKeyJSON := range fileJSON.EncryptedPrivateKeys {
		cipher, err := hex.DecodeString(encryptedPrivateKeyJSON.Cipher)
		if err != nil {
			return err
		}

		salt, err := hex.DecodeString(encryptedPrivateKeyJSON.Salt)
		if err != nil {
			return err
		}

		d.EncryptedMnemonics[i] = &EncryptedMnemonic{
			cipher: cipher,
			salt:   salt,
		}
	}

	return nil
}

// SetPath sets the path where the file is saved to.
func (d *File) SetPath(params *dagconfig.Params, path string, forceOverride bool) error {
	if path == "" {
		path = defaultKeysFile(params)
	}

	if !forceOverride {
		exists, err := pathExists(path)
		if err != nil {
			return err
		}

		if exists {
			reader := bufio.NewReader(os.Stdin)
			fmt.Printf("The file %s already exists. Are you sure you want to override it (type 'y' to approve)? ", d.path)
			line, err := utils.ReadLine(reader)
			if err != nil {
				return err
			}

			if string(line) != "y" {
				return errors.Errorf("aborted setting the file path to %s", path)
			}
		}
	}
	d.path = path
	return nil
}

// Path returns the file path.
func (d *File) Path() string {
	return d.path
}

// SetLastUsedExternalIndex sets the last used index in the external key
// chain, and saves the file with the updated data.
func (d *File) SetLastUsedExternalIndex(index uint32) error {
	return d.setLastUsedIndex(&d.lastUsedExternalIndex, index)
}

// LastUsedExternalIndex returns the last used index in the external key
// chain and saves the file with the updated data.
func (d *File) LastUsedExternalIndex() uint32 {
	return d.lastUsedExternalIndex
}

// ReserveExternalIndex is ReserveInternalIndex for the external key chain.
func (d *File) ReserveExternalIndex(index uint32) error {
	previous := d.lastUsedExternalIndex
	if err := d.SetLastUsedExternalIndex(index); err != nil {
		d.lastUsedExternalIndex = previous
		return err
	}
	return nil
}

// SetLastUsedInternalIndex sets the last used index in the internal key chain, and saves the file.
func (d *File) SetLastUsedInternalIndex(index uint32) error {
	return d.setLastUsedIndex(&d.lastUsedInternalIndex, index)
}

func (d *File) setLastUsedIndex(current *uint32, index uint32) error {
	if *current == index {
		return nil
	}

	previous := *current
	*current = index
	renamed, err := d.save()
	// After the rename, readers see the new index even if syncing the directory fails.
	if !renamed {
		*current = previous
	}
	return err
}

// ReserveInternalIndex saves an index before issuing its address. If the save fails, the
// address is still unissued and the daemon can retry the same index, even if the replacement
// file is already visible after a failed directory sync.
func (d *File) ReserveInternalIndex(index uint32) error {
	previous := d.lastUsedInternalIndex
	if err := d.SetLastUsedInternalIndex(index); err != nil {
		d.lastUsedInternalIndex = previous
		return err
	}
	return nil
}

// LastUsedInternalIndex returns the last used index in the internal key chain
func (d *File) LastUsedInternalIndex() uint32 {
	return d.lastUsedInternalIndex
}

// DecryptMnemonics returns the decrypted mnemonics without writing the keys file.
// A caller that holds the lock may save the detected legacy thread count with its updates.
func (d *File) DecryptMnemonics(password string) ([]string, error) {
	passwordBytes := []byte(password)

	var numThreads uint8
	if len(d.EncryptedMnemonics) > 0 {
		var err error
		numThreads, err = d.numThreads(passwordBytes)
		if err != nil {
			return nil, err
		}
	}

	privateKeys := make([]string, len(d.EncryptedMnemonics))
	for i, encryptedPrivateKey := range d.EncryptedMnemonics {
		var err error
		privateKeys[i], err = decryptMnemonic(numThreads, encryptedPrivateKey, passwordBytes)
		if err != nil {
			return nil, err
		}
	}

	return privateKeys, nil
}

// ReadKeysFile returns the data related to the keys file
func ReadKeysFile(netParams *dagconfig.Params, path string) (*File, error) {
	if path == "" {
		path = defaultKeysFile(netParams)
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	decodedFile := &keysFileJSON{}
	err = decoder.Decode(&decodedFile)
	if err != nil {
		return nil, err
	}

	keysFile := &File{
		path: path,
	}
	err = keysFile.fromJSON(decodedFile)
	if err != nil {
		return nil, err
	}

	return keysFile, nil
}

// ReadLockedKeysFile acquires the wallet's lock before opening the keys file.
// The caller holds the returned lock until it calls unlock or the process exits.
func ReadLockedKeysFile(netParams *dagconfig.Params, path string) (file *File, unlock func() error, err error) {
	if path == "" {
		path = defaultKeysFile(netParams)
	}
	unlock, err = tryLockKeysFile(path)
	if err != nil {
		return nil, nil, err
	}
	file, err = ReadKeysFile(netParams, path)
	if err != nil {
		_ = unlock()
		return nil, nil, err
	}
	return file, unlock, nil
}

func createFileDirectoryIfDoesntExist(path string) error {
	dir := filepath.Dir(path)
	exists, err := pathExists(dir)
	if err != nil {
		return err
	}

	if exists {
		return nil
	}

	return os.MkdirAll(dir, 0o700)
}

func pathExists(path string) (bool, error) {
	_, err := os.Stat(path)

	if err == nil {
		return true, nil
	}

	if os.IsNotExist(err) {
		return false, nil
	}

	return false, err
}

// Save writes the file contents to the disk atomically: write to a temp file in the same directory,
// fsync it, rename it over the real path, then fsync the directory - rather than truncating and
// overwriting the existing file's bytes in place.
//
// The previous implementation opened with O_WRONLY|O_CREATE (no O_TRUNC) and encoded directly over
// the existing bytes with no fsync at all. A shorter new encoding left the old file's tail behind
// (harmless today only because ReadKeysFile's json.Decoder.Decode stops at the first value), and -
// more seriously - a crash or power loss mid-write, which can happen on every NewAddress or
// change-address save the daemon does, could leave a truncated or mixed file holding the encrypted
// mnemonics, unrecoverable on the next load. Writing to a new file and renaming it into place means
// a crash before the rename leaves the original file untouched, and POSIX guarantees the rename
// itself is atomic - readers never see a partial file. The on-disk JSON format itself is unchanged.
func (d *File) Save() error {
	_, err := d.save()
	return err
}

// save reports whether the replacement file was renamed into place.
func (d *File) save() (bool, error) {
	if d.path == "" {
		return false, errors.New("cannot save a file with uninitialized path")
	}

	err := createFileDirectoryIfDoesntExist(d.path)
	if err != nil {
		return false, err
	}

	dir := filepath.Dir(d.path)
	tempFile, err := os.CreateTemp(dir, filepath.Base(d.path)+".tmp-*")
	if err != nil {
		return false, err
	}
	tempPath := tempFile.Name()
	// A no-op once the rename below has succeeded (the path no longer exists); only cleans up a
	// leftover temp file when Save returns early.
	defer os.Remove(tempPath)

	encoder := json.NewEncoder(tempFile)
	err = encoder.Encode(d.toJSON())
	if err != nil {
		tempFile.Close()
		return false, err
	}

	err = tempFile.Sync()
	if err != nil {
		tempFile.Close()
		return false, err
	}
	err = tempFile.Close()
	if err != nil {
		return false, err
	}

	directory, err := openSyncDir(dir)
	if err != nil {
		return false, err
	}
	defer directory.Close()

	err = renameFile(tempPath, d.path)
	if err != nil {
		return false, err
	}

	return true, directory.Sync()
}

// SyncDirectory syncs the keys file's directory, which makes an earlier rename of the file durable.
// A command that finds no work calls it, because an earlier run may have renamed the file and then
// failed to sync the directory.
func (d *File) SyncDirectory() error {
	directory, err := openSyncDir(filepath.Dir(d.path))
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

type syncDirectory interface {
	Sync() error
	Close() error
}

// openSyncDir allows tests to inject a failure after the rename.
var openSyncDir = openDirectoryForSync

// renameFile is os.Rename, as a variable so tests can fail Save at its last step on every platform.
var renameFile = os.Rename

const defaultNumThreads = 8

func (d *File) numThreads(password []byte) (uint8, error) {
	// There's a bug in v0 wallets where the number of threads
	// was determined by the number of logical CPUs at the machine,
	// which made the authentication non-deterministic across platforms.
	// In order to solve it we introduce v1 where the number of threads
	// is constant, and brute force the number of threads in v0.

	if d.Version != 0 {
		return defaultNumThreads, nil
	}

	numThreads, err := d.detectNumThreads(password, d.EncryptedMnemonics[0])
	if err != nil {
		return 0, err
	}

	d.NumThreads = numThreads
	return numThreads, nil
}

func (d *File) detectNumThreads(password []byte, encryptedMnemonic *EncryptedMnemonic) (uint8, error) {
	firstGuessNumThreads := d.NumThreads
	if d.NumThreads == 0 {
		numThreads, err := strconv.ParseUint(strconv.Itoa(runtime.NumCPU()), 10, 8)
		if err != nil {
			return 0, err
		}
		firstGuessNumThreads = uint8(numThreads)
	}
	_, err := decryptMnemonic(firstGuessNumThreads, encryptedMnemonic, password)
	if err != nil {
		if !strings.Contains(err.Error(), "message authentication failed") {
			return 0, err
		}
	} else {
		return firstGuessNumThreads, nil
	}

	for numThreadsGuess := uint8(1); ; numThreadsGuess++ {
		if numThreadsGuess == firstGuessNumThreads {
			continue
		}

		_, err := decryptMnemonic(numThreadsGuess, encryptedMnemonic, password)
		if err != nil {
			const maxTries = 255
			if numThreadsGuess == maxTries || !strings.Contains(err.Error(), "message authentication failed") {
				return 0, err
			}
		} else {
			return numThreadsGuess, nil
		}
	}
}

func getAEAD(threads uint8, password, salt []byte) (cipher.AEAD, error) {
	key := argon2.IDKey(password, salt, 1, 64*1024, threads, 32)
	return chacha20poly1305.NewX(key)
}

func decryptMnemonic(numThreads uint8, encryptedPrivateKey *EncryptedMnemonic, password []byte) (string, error) {
	aead, err := getAEAD(numThreads, password, encryptedPrivateKey.salt)
	if err != nil {
		return "", err
	}

	if len(encryptedPrivateKey.cipher) < aead.NonceSize() {
		return "", errors.New("ciphertext too short")
	}

	// Split nonce and ciphertext.
	nonce, ciphertext := encryptedPrivateKey.cipher[:aead.NonceSize()], encryptedPrivateKey.cipher[aead.NonceSize():]

	// Decrypt the message and check it wasn't tampered with.
	decrypted, err := aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}

	return string(decrypted), nil
}

// flockMap is a map that holds all lock file handlers. This map guarantees that
// the associated locked file handler will never get cleaned by the GC, because
// once they are cleaned the associated file will be unlocked.
var (
	flockMap = make(map[string]*flock.Flock)
	flockMu  sync.Mutex
)

// TryLock tries to acquire an exclusive lock for the file.
func (d *File) TryLock() error {
	if err := createFileDirectoryIfDoesntExist(d.path); err != nil {
		return err
	}
	_, err := tryLockKeysFile(d.path)
	return err
}

func tryLockKeysFile(path string) (func() error, error) {
	flockMu.Lock()
	defer flockMu.Unlock()
	if _, ok := flockMap[path]; ok {
		return nil, errors.Errorf("file %s is already locked", path)
	}
	lockFile := flock.New(path + ".lock")
	success, err := lockFile.TryLock()
	if err != nil {
		return nil, err
	}
	if !success {
		return nil, errors.Errorf("%s is locked and cannot be used; stop any active wallet command using it", path)
	}
	flockMap[path] = lockFile
	return func() error {
		flockMu.Lock()
		defer flockMu.Unlock()
		if flockMap[path] != lockFile {
			return nil
		}
		if err := lockFile.Unlock(); err != nil {
			return err
		}
		delete(flockMap, path)
		return nil
	}, nil
}
