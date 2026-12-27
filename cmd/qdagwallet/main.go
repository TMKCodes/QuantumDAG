package main

import (
	"github.com/pkg/errors"
)

func main() {
	subCmd, config := parseCommandLine()
	var err error
	switch subCmd {
	case createSubCmd:
		err = create(config.(*createConfig))
	case balanceSubCmd:
		err = balance(config.(*balanceConfig))
	case utxosSubCmd:
		err = utxos(config.(*utxosConfig))
	case autoCompoundSubCmd:
		err = autoCompound(config.(*autoCompoundConfig))
	case sendSubCmd:
		err = send(config.(*sendConfig))
	case protectSubCmd:
		err = protect(config.(*protectConfig))
	case voteSubCmd:
		err = vote(config.(*voteConfig))
	case createUnsignedTransactionSubCmd:
		err = createUnsignedTransaction(config.(*createUnsignedTransactionConfig))
	case signSubCmd:
		err = sign(config.(*signConfig))
	case broadcastSubCmd:
		err = broadcast(config.(*broadcastConfig))
	case parseSubCmd:
		err = parse(config.(*parseConfig))
	case showAddressesSubCmd:
		err = showAddresses(config.(*showAddressesConfig))
	case newAddressSubCmd:
		err = newAddress(config.(*newAddressConfig))
	case dumpUnencryptedDataSubCmd:
		err = dumpUnencryptedData(config.(*dumpUnencryptedDataConfig))
	case importPrivateKeySubCmd:
		err = importPrivateKey(config.(*importPrivateKeyConfig))
	case importWebWalletSubCmd:
		err = importWebWallet(config.(*importWebWalletConfig))
	case startDaemonSubCmd:
		err = startDaemon(config.(*startDaemonConfig))
	case sweepSubCmd:
		err = sweep(config.(*sweepConfig))
	case versionSubCmd:
		showVersion()
	case getDaemonVersionSubCmd:
		err = getDaemonVersion(config.(*getDaemonVersionConfig))
	default:
		if mldsaKeysConf, ok := config.(mldsaKeysConfig); ok {
			err = mldsaKeysConf.run()
			break
		}
		err = errors.Errorf("unknown sub-command '%s'", subCmd)
	}

	if err != nil {
		printErrorAndExit(err)
	}
}
