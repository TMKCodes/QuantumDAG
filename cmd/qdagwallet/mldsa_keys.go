package main

import (
	"bytes"
	"fmt"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/keys"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/pkg/errors"
)

// generateMLDSAKeys extends the wallet's single pool or the pools of its local cosigners.
// The keys file stays locked from the read through the save so the indexes and pools
// come from the same snapshot.
func generateMLDSAKeys(conf *generateMLDSAKeysConfig) error {
	level := conf.level
	count := conf.Count
	implicit := !conf.countSet && count == 0
	if !implicit && count == 0 {
		return errors.New("--count must be positive")
	}
	if count > keys.MLDSAAddressIndexLimit {
		return errors.Errorf("--count must be at most %d, the end of the addressable range", keys.MLDSAAddressIndexLimit)
	}

	keysFile, unlock, err := keys.ReadLockedKeysFile(conf.NetParams(), conf.KeysFile)
	if err != nil {
		return err
	}
	defer unlock()
	if len(keysFile.EncryptedMnemonics) == 0 {
		return errors.Errorf("this wallet holds no mnemonic to derive %s keys from", level)
	}
	if implicit {
		var limited bool
		count, limited = keysFile.DefaultMLDSAKeyCount()
		if limited {
			fmt.Printf("The address index limit leaves fewer than %d future indexes per key chain.\n",
				libqdagwallet.DefaultMLDSAKeyPoolSize)
		}
	}

	pool, cosigners := keysFile.MLDSAKeyPool(level), keysFile.MLDSACosigners(level)
	isMultisig := len(keysFile.ExtendedPublicKeys) > 1
	if !isMultisig {
		if count <= pool.Size() {
			if err := keysFile.SyncDirectory(); err != nil {
				return err
			}
			fmt.Printf("The wallet already has %s keys for at least %d indexes per key chain\n", level, pool.Size())
			return nil
		}
		if implicit {
			existing, missing := mldsaPoolGrowth(pool, count)
			// Growth also derives the stored hashes again to check them; the storage limit bounds that.
			if err := checkImplicitMLDSAGrowth(count, existing+missing, missing, existing+missing, missing); err != nil {
				return err
			}
		}
	}

	password := conf.Password
	if password == "" {
		password = keys.GetPassword("Password:")
	}
	mnemonics, err := keysFile.DecryptMnemonics(password)
	if err != nil {
		return err
	}

	correctedLocalPool := false
	replaced := 0
	if !isMultisig {
		rebuilt, matches, err := pool.Rebuild(level, mnemonics[0], count, false)
		if err != nil {
			return err
		}
		if !matches {
			correctedLocalPool = true
			replaced = mldsaHashesReplaced(pool, rebuilt)
		}
		keysFile.SetMLDSAKeyPool(level, rebuilt)
	} else {
		needed := make(map[string]string, len(mnemonics))
		for _, mnemonic := range mnemonics {
			publicKey, err := libqdagwallet.MasterPublicKeyFromMnemonic(conf.NetParams(), mnemonic, true)
			if err != nil {
				return err
			}
			if cosigners[publicKey].Size() < count {
				needed[publicKey] = mnemonic
			}
		}
		if len(needed) == 0 {
			if err := keysFile.SyncDirectory(); err != nil {
				return err
			}
			fmt.Printf("The local cosigners already have %s keys for at least %d indexes per key chain\n", level, count)
			return nil
		}
		if implicit {
			var stored, added, work uint64
			for _, pool := range cosigners {
				existing, _ := mldsaPoolGrowth(pool, 0)
				stored += existing
			}
			for publicKey := range needed {
				existing, missing := mldsaPoolGrowth(cosigners[publicKey], count)
				stored += missing
				added += missing
				work += existing + missing
			}
			if err := checkImplicitMLDSAGrowth(count, stored, added, work, work); err != nil {
				return err
			}
		}

		if cosigners == nil {
			cosigners = make(map[string]*keys.MLDSAKeyPool, len(needed))
			keysFile.SetMLDSACosigners(level, cosigners)
		}
		for publicKey, mnemonic := range needed {
			pool, matches, err := cosigners[publicKey].Rebuild(level, mnemonic, count, true)
			if err != nil {
				return err
			}
			if !matches {
				if implicit {
					return errors.Errorf("the stored %s pool for this account differs from the keys derived "+
						"from the mnemonic; run %s --count %d to rebuild it", level, generateMLDSAKeysSubCmd(level), count)
				}
				correctedLocalPool = true
			}
			cosigners[publicKey] = pool
		}
	}

	if err := keysFile.Save(); err != nil {
		return err
	}
	fmt.Printf("Wrote %s keys for at least %d indexes per key chain into %s\n", level, count, keysFile.Path())
	if replaced > 0 {
		fmt.Printf("Replaced %d stored %s key hashes that differed from the keys derived from the mnemonic.\n", replaced, level)
	}
	if correctedLocalPool {
		fmt.Printf("Rebuilt the stored %s pool for this account from the mnemonic.\n", level)
	}
	if isMultisig {
		fmt.Printf("Share them with the other cosigners with \"qdagwallet %s\"\n", exportMLDSAKeysSubCmd(level))
	}
	return nil
}

// mldsaHashesReplaced counts the stored hashes that a rebuilt pool replaces.
func mldsaHashesReplaced(stored, rebuilt *keys.MLDSAKeyPool) (replaced int) {
	count := func(stored, rebuilt [][]byte) {
		for i, hash := range stored {
			if !bytes.Equal(hash, rebuilt[i]) {
				replaced++
			}
		}
	}
	count(stored.ExternalPublicKeyHashes, rebuilt.ExternalPublicKeyHashes)
	count(stored.InternalPublicKeyHashes, rebuilt.InternalPublicKeyHashes)
	return replaced
}

func mldsaPoolGrowth(pool *keys.MLDSAKeyPool, count uint32) (existing, missing uint64) {
	var receive, change uint64
	if pool != nil {
		receive = uint64(len(pool.ExternalPublicKeyHashes))
		change = uint64(len(pool.InternalPublicKeyHashes))
	}
	target := uint64(count)
	return receive + change, max(receive, target) - receive + max(change, target) - change
}

// checkImplicitMLDSAGrowth applies the default run's limits: work against the derivation limit and
// stored against the storage limit. It reports added (new hashes) and derived (all hashes the run derives).
func checkImplicitMLDSAGrowth(count uint32, stored, added, derived, work uint64) error {
	const (
		maxDerivations = 20_000
		maxHashBytes   = 2 << 20
		// Each 32-byte hash is written as 64 hex digits with quotes and a separator.
		bytesPerHash = 67
	)
	estimatedBytes := stored * bytesPerHash
	if work > maxDerivations || estimatedBytes > maxHashBytes {
		return errors.Errorf("default generation would add %d new hashes, derive %d hashes in all and store about %d bytes "+
			"of hashes; pass --count %d to request this explicitly or choose a smaller --count", added, derived, estimatedBytes, count)
	}
	return nil
}

// exportMLDSAKeys writes the multisig wallet's cosigner keys of one ML-DSA level for the other cosigners.
// It needs no password: the pools hold public key hashes only.
func exportMLDSAKeys(conf *exportMLDSAKeysConfig) error {
	keysFile, err := keys.ReadKeysFile(conf.NetParams(), conf.KeysFile)
	if err != nil {
		return err
	}
	count, err := keysFile.ExportMLDSACosigners(conf.level, conf.NetParams(), conf.OutputFile)
	if err != nil {
		return err
	}
	fmt.Printf("Wrote the %s keys of %d cosigner(s) into %s\n", conf.level, count, conf.OutputFile)
	return nil
}

// importMLDSAKeys adds another cosigner's exported ML-DSA keys to the multisig wallet.
func importMLDSAKeys(conf *importMLDSAKeysConfig) error {
	// Lock before reading, so a concurrent generation's save is not overwritten with an older snapshot.
	keysFile, unlock, err := keys.ReadLockedKeysFile(conf.NetParams(), conf.KeysFile)
	if err != nil {
		return errors.Wrapf(err, "stop the wallet daemon before importing %s keys", conf.level)
	}
	defer unlock()
	count, err := keysFile.ImportMLDSACosigners(conf.level, conf.NetParams(), conf.InputFile)
	if err != nil {
		return err
	}
	err = keysFile.Save()
	if err != nil {
		return err
	}

	missing := 0
	for _, extendedPublicKey := range keysFile.ExtendedPublicKeys {
		if _, ok := keysFile.MLDSACosigners(conf.level)[extendedPublicKey]; !ok {
			missing++
		}
	}
	fmt.Printf("Imported the %s keys of %d cosigner(s) into %s\n", conf.level, count, keysFile.Path())
	if missing > 0 {
		fmt.Printf("%[1]s keys of %[2]d cosigner(s) are still missing; %[1]s addresses need all of them\n", conf.level, missing)
	}
	return nil
}
