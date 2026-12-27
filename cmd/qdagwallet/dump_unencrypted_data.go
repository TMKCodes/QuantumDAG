package main

import (
	"bufio"
	"fmt"
	"os"

	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/keys"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/utils"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"

	"github.com/pkg/errors"
)

func dumpUnencryptedData(conf *dumpUnencryptedDataConfig) error {
	if !conf.Yes {
		err := confirmDump()
		if err != nil {
			return err
		}
	}

	keysFile, err := keys.ReadKeysFile(conf.NetParams(), conf.KeysFile)
	if err != nil {
		return err
	}

	if len(conf.Password) == 0 {
		conf.Password = keys.GetPassword("Password:")
	}
	if keysFile.IsImported() {
		return dumpImportedWallet(keysFile, conf.Password)
	}

	mnemonics, err := keysFile.DecryptMnemonics(conf.Password)
	if err != nil {
		return err
	}

	mnemonicPublicKeys := make(map[string]struct{})
	for i, mnemonic := range mnemonics {
		fmt.Printf("Mnemonic #%d:\n%s\n\n", i+1, mnemonic)
		publicKey, err := libqdagwallet.MasterPublicKeyFromMnemonic(conf.NetParams(), mnemonic, len(keysFile.ExtendedPublicKeys) > 1)
		if err != nil {
			return err
		}

		mnemonicPublicKeys[publicKey] = struct{}{}
	}

	i := 1
	for _, extendedPublicKey := range keysFile.ExtendedPublicKeys {
		if _, exists := mnemonicPublicKeys[extendedPublicKey]; exists {
			continue
		}

		fmt.Printf("Extended Public key #%d:\n%s\n\n", i, extendedPublicKey)
		i++
	}

	fmt.Printf("Minimum number of signatures: %d\n", keysFile.MinimumSignatures)
	fmt.Print(mldsaBackupNotice(keysFile, conf.NetParams().Name))
	return nil
}

// mldsaBackupNotice describes the extra data needed to restore an ML-DSA multisig wallet.
func mldsaBackupNotice(keysFile *keys.File, network string) string {
	if len(keysFile.ExtendedPublicKeys) < 2 {
		return ""
	}
	signingMode := "Schnorr"
	if keysFile.ECDSA {
		signingMode = "ECDSA"
	}
	notice := ""
	for _, level := range mldsa.Levels {
		if len(keysFile.MLDSACosigners(level)) == 0 {
			continue
		}
		if notice == "" {
			notice = fmt.Sprintf("\nUse the same network (%s) and secp256k1 signing mode (%s) when restoring this wallet.\n",
				network, signingMode)
		}
		notice += fmt.Sprintf("Restoring %s multisig addresses requires public key hashes from every cosigner. "+
			"Keep a trusted export covering every cosigner and every used index on both key chains.\n"+
			"Create it with \"qdagwallet %s --output <file>\". Refresh the export after growing or importing pools.\n"+
			"Restore the saved hashes with \"qdagwallet %s --input <file>\". "+
			"An available mnemonic can regenerate its own cosigner's pool with \"qdagwallet %s --count <n>\".\n",
			level, exportMLDSAKeysSubCmd(level), importMLDSAKeysSubCmd(level), generateMLDSAKeysSubCmd(level))
	}
	return notice
}

func dumpImportedWallet(keysFile *keys.File, password string) error {
	secret, err := keysFile.DecryptImportedSecret(password)
	if err != nil {
		return err
	}

	switch keysFile.Imported.Type {
	case libqdagwallet.ImportedKeyTypePrivateKey:
		fmt.Printf("Private key:\n%s\n\n", secret)
	case libqdagwallet.ImportedKeyTypeQDAGWebWallet:
		fmt.Printf("Web wallet secret (%d imported keys):\n%s\n\n", len(keysFile.Imported.Keys), secret)
	default:
		fmt.Printf("Imported %s secret:\n%s\n\n", keysFile.Imported.Type, secret)
	}
	return nil
}

func confirmDump() error {
	reader := bufio.NewReader(os.Stdin)
	fmt.Printf("This operation will print your unencrypted keys on the screen. Anyone that sees this information " +
		"will be able to steal your funds. Are you sure you want to proceed (y/N)? ")
	line, err := utils.ReadLine(reader)
	if err != nil {
		return err
	}

	fmt.Println()

	if string(line) != "y" {
		return errors.Errorf("Dump aborted by user")
	}

	return nil
}
