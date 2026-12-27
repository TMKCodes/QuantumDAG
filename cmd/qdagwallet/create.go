package main

import (
	"bufio"
	"fmt"
	"os"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet/bip32"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/utils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/pkg/errors"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/keys"
)

func create(conf *createConfig) error {
	if conf.RawMnemonic && conf.NormalizeMnemonic {
		return errors.New("--raw-mnemonic and --normalize-mnemonic are mutually exclusive")
	}

	var encryptedMnemonics []*keys.EncryptedMnemonic
	var signerExtendedPublicKeys []string
	var mldsaKeyPools keys.MLDSAKeyPools
	var err error
	isMultisig := conf.NumPublicKeys > 1
	if !conf.Import {
		encryptedMnemonics, signerExtendedPublicKeys, mldsaKeyPools, err = keys.CreateMnemonics(conf.NetParams(), conf.NumPrivateKeys, conf.Password, isMultisig)
	} else {
		encryptedMnemonics, signerExtendedPublicKeys, mldsaKeyPools, err = keys.ImportMnemonics(conf.NetParams(), conf.NumPrivateKeys, conf.Password, isMultisig, conf.RawMnemonic, conf.NormalizeMnemonic)
	}
	if err != nil {
		return err
	}

	for i, extendedPublicKey := range signerExtendedPublicKeys {
		fmt.Printf("Extended public key of mnemonic #%d:\n%s\n\n", i+1, extendedPublicKey)
	}

	fmt.Printf("Notice the above is neither a secret key to your wallet " +
		"(use \"qdagwallet dump-unencrypted-data\" to see a secret seed phrase) " +
		"nor a wallet public address (use \"qdagwallet new-address\" to create and see one)\n\n")

	extendedPublicKeys := make([]string, conf.NumPrivateKeys, conf.NumPublicKeys)
	copy(extendedPublicKeys, signerExtendedPublicKeys)
	reader := bufio.NewReader(os.Stdin)
	for i := conf.NumPrivateKeys; i < conf.NumPublicKeys; i++ {
		fmt.Printf("Enter public key #%d here:\n", i+1)
		extendedPublicKey, err := utils.ReadLine(reader)
		if err != nil {
			return err
		}

		_, err = bip32.DeserializeExtendedKey(string(extendedPublicKey))
		if err != nil {
			return errors.Wrapf(err, "%s is invalid extended public key", string(extendedPublicKey))
		}

		fmt.Println()

		extendedPublicKeys = append(extendedPublicKeys, string(extendedPublicKey))
	}

	// For a read only wallet the cosigner index is 0
	cosignerIndex := uint32(0)
	if len(signerExtendedPublicKeys) > 0 {
		cosignerIndex, err = libqdagwallet.MinimumCosignerIndex(signerExtendedPublicKeys, extendedPublicKeys)
		if err != nil {
			return err
		}
	}

	file := keys.File{
		Version:            keys.LastVersion,
		EncryptedMnemonics: encryptedMnemonics,
		ExtendedPublicKeys: extendedPublicKeys,
		MinimumSignatures:  conf.MinimumSignatures,
		CosignerIndex:      cosignerIndex,
		ECDSA:              conf.ECDSA,
	}
	supportsMLDSAMultisig := libqdagwallet.SupportsMLDSAMultisig(len(extendedPublicKeys), conf.MinimumSignatures)
	file.SetMLDSAKeys(mldsaKeyPools, isMultisig)
	if supportsMLDSAMultisig {
		fmt.Printf("For ML-DSA multisig addresses, every cosigner has to import the others' ML-DSA keys: "+
			"run \"qdagwallet %s\" here and \"qdagwallet %s\" with the other cosigners' files. ML-DSA-65 and "+
			"ML-DSA-87 have the same commands, and need them only for addresses of their level\n\n",
			exportMLDSAKeysSubCmd(mldsa.Level44), importMLDSAKeysSubCmd(mldsa.Level44))
	}

	err = file.SetPath(conf.NetParams(), conf.KeysFile, conf.Yes)
	if err != nil {
		return err
	}

	err = file.TryLock()
	if err != nil {
		return err
	}

	err = file.Save()
	if err != nil {
		return err
	}

	fmt.Printf("Wrote the keys into %s\n", file.Path())
	if conf.Import && supportsMLDSAMultisig {
		fmt.Printf("Newly generated cosigner pools initially cover address indexes below %d. ML-DSA-only history "+
			"beyond the imported pools cannot reveal the missing indexes. Use longer pools from backup, or have "+
			"each cosigner run \"qdagwallet %s --count <n>\" with n above the highest index used and exchange the "+
			"longer pools with \"qdagwallet %s\" and \"qdagwallet %s\". Do the same for each other ML-DSA level used.\n",
			libqdagwallet.DefaultMLDSAKeyPoolSize, generateMLDSAKeysSubCmd(mldsa.Level44),
			exportMLDSAKeysSubCmd(mldsa.Level44), importMLDSAKeysSubCmd(mldsa.Level44))
	} else if conf.Import && file.MLDSA44 != nil {
		fmt.Printf("The wallet holds keys of every ML-DSA level for address indexes below %d. If it used ML-DSA addresses at "+
			"higher indexes before, run \"qdagwallet %s --count <n>\" with n above the highest index it used, or the "+
			"same command of the level it used: coins on those addresses are not shown until then.\n",
			file.MLDSA44.Size(), generateMLDSAKeysSubCmd(mldsa.Level44))
	}
	return nil
}
