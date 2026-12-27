package keys

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"

	"github.com/pkg/errors"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// mldsaCosignerKeysFileJSON is the file cosigners of an ML-DSA multisig exchange. It holds only
// public key hashes - nothing in it can spend - but a cosigner who imports a wrong hash for someone
// else creates addresses that cosigner cannot sign for, so it should arrive over a channel the
// cosigners trust, like the extended public keys themselves.
//
// A file holds the keys of one level, and each level has its own field. "cosigners" is ML-DSA-44, as it
// was before the others existed: a level field beside it would be ignored by older versions, which
// would then import the hashes as ML-DSA-44 keys and create addresses nobody can spend from.
type mldsaCosignerKeysFileJSON struct {
	Network          string             `json:"network"`
	Cosigners        mldsaCosignersJSON `json:"cosigners,omitempty"`
	MLDSA65Cosigners mldsaCosignersJSON `json:"mldsa65Cosigners,omitempty"`
	MLDSA87Cosigners mldsaCosignersJSON `json:"mldsa87Cosigners,omitempty"`
}

func (f *mldsaCosignerKeysFileJSON) cosigners(level mldsa.Level) *mldsaCosignersJSON {
	switch level {
	case mldsa.Level65:
		return &f.MLDSA65Cosigners
	case mldsa.Level87:
		return &f.MLDSA87Cosigners
	default:
		return &f.Cosigners
	}
}

// ExportMLDSACosigners writes every cosigner key pool of level this wallet holds - its own and any
// already imported - to path, for the other cosigners to import.
func (d *File) ExportMLDSACosigners(level mldsa.Level, params *dagconfig.Params, path string) (int, error) {
	if len(d.ExtendedPublicKeys) < 2 {
		return 0, errors.Errorf("%s key export is for multisig wallets; a single-sig wallet has nothing to share", level)
	}
	cosigners := d.MLDSACosigners(level)
	if len(cosigners) == 0 {
		return 0, errors.Errorf("this wallet holds no %s keys; run \"qdagwallet generate-mldsa%d-keys\" first", level, level.Number())
	}
	fileJSON := &mldsaCosignerKeysFileJSON{Network: params.Name}
	*fileJSON.cosigners(level) = mldsaCosignersToJSON(cosigners)
	encoded, err := json.MarshalIndent(fileJSON, "", "  ")
	if err != nil {
		return 0, err
	}
	return len(cosigners), os.WriteFile(path, encoded, 0o600)
}

// ImportMLDSACosigners reads a cosigner key file written by ExportMLDSACosigners for level and
// adds the pools of this wallet's cosigners to it. A pool for a key that is not one of this wallet's
// extended public keys is refused rather than skipped: it means the file belongs to another wallet.
// An import only adds cosigners' keys; this wallet's own keys come from its mnemonics
// (generate-mldsa<level>-keys), so a copy of them in the file must agree with the stored pool on the
// indexes both cover, and is otherwise ignored, including its extra indexes. Nothing is changed unless the whole file is accepted.
// It returns how many cosigner pools were added or extended.
func (d *File) ImportMLDSACosigners(level mldsa.Level, params *dagconfig.Params, path string) (int, error) {
	if len(d.ExtendedPublicKeys) < 2 {
		return 0, errors.Errorf("%s key import is for multisig wallets", level)
	}
	localKeys, localKeysKnown := d.KnownLocalCosignerKeys()
	if !localKeysKnown {
		return 0, errors.Errorf("cannot tell which of this wallet's extended public keys belong to its own mnemonics, "+
			"so %s keys cannot be imported into it", level)
	}
	encoded, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	var fileJSON mldsaCosignerKeysFileJSON
	err = json.Unmarshal(encoded, &fileJSON)
	if err != nil {
		return 0, errors.Wrapf(err, "%s is not an %s cosigner key file", path, level)
	}
	if fileJSON.Network != params.Name {
		return 0, errors.Errorf("%s holds keys for %s, not %s", path, fileJSON.Network, params.Name)
	}
	for _, other := range mldsa.Levels {
		if other != level && len(*fileJSON.cosigners(other)) > 0 {
			return 0, errors.Errorf("%s holds %s keys, not %s keys; import it with \"qdagwallet import-mldsa%d-keys\"",
				path, other, level, other.Number())
		}
	}
	cosigners, err := mldsaCosignersFromJSON(*fileJSON.cosigners(level))
	if err != nil {
		return 0, err
	}

	isCosigner := make(map[string]bool, len(d.ExtendedPublicKeys))
	for _, extendedPublicKey := range d.ExtendedPublicKeys {
		isCosigner[extendedPublicKey] = true
	}
	for extendedPublicKey := range cosigners {
		if !isCosigner[extendedPublicKey] {
			return 0, errors.Errorf("%s holds %s keys for %s, which is not a cosigner of this wallet", path, level, extendedPublicKey)
		}
	}

	// The same cosigner's keys at the same indexes never change. So an imported pool must agree with
	// the stored one on every index both cover, and each key chain of another cosigner's pool keeps the
	// longer of the two; neither chain ever shrinks. Pools of this wallet's own keys are never changed.
	updates := make(map[string]*MLDSAKeyPool, len(cosigners))
	longer := func(a, b [][]byte) [][]byte {
		if len(b) > len(a) {
			return b
		}
		return a
	}
	stored := d.MLDSACosigners(level)
	for extendedPublicKey, pool := range cosigners {
		existing := stored[extendedPublicKey]
		if existing != nil && !existing.agreesWith(pool) {
			return 0, errors.Errorf("%s holds %s keys for %s that differ from the ones this wallet already has",
				path, level, extendedPublicKey)
		}
		if slices.Contains(localKeys, extendedPublicKey) {
			continue
		}
		if existing == nil {
			updates[extendedPublicKey] = pool
			continue
		}
		merged := &MLDSAKeyPool{
			ExternalPublicKeyHashes: longer(existing.ExternalPublicKeyHashes, pool.ExternalPublicKeyHashes),
			InternalPublicKeyHashes: longer(existing.InternalPublicKeyHashes, pool.InternalPublicKeyHashes),
		}
		if len(merged.ExternalPublicKeyHashes) != len(existing.ExternalPublicKeyHashes) ||
			len(merged.InternalPublicKeyHashes) != len(existing.InternalPublicKeyHashes) {
			updates[extendedPublicKey] = merged
		}
	}

	if stored == nil {
		stored = make(map[string]*MLDSAKeyPool, len(updates))
		d.SetMLDSACosigners(level, stored)
	}
	for extendedPublicKey, pool := range updates {
		stored[extendedPublicKey] = pool
	}
	return len(updates), nil
}

// agreesWith reports whether p and other hold the same hash at every index of both key chains that
// both cover.
func (p *MLDSAKeyPool) agreesWith(other *MLDSAKeyPool) bool {
	agree := func(a, b [][]byte) bool {
		for i := range min(len(a), len(b)) {
			if !bytes.Equal(a[i], b[i]) {
				return false
			}
		}
		return true
	}
	return agree(p.ExternalPublicKeyHashes, other.ExternalPublicKeyHashes) &&
		agree(p.InternalPublicKeyHashes, other.InternalPublicKeyHashes)
}
