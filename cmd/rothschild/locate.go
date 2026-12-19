package main

import (
	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"github.com/pkg/errors"
)

// balanceSource is the part of the RPC client the address search uses.
type balanceSource interface {
	GetBalancesByAddresses(addresses []string) (*appmessage.GetBalancesByAddressesResponseMessage, error)
}

// selection is how the run's address was chosen.
type selection struct {
	kind     keyType
	location keyLocation
	// searched are the key types whose addresses were searched for coins.
	searched []keyType
	// requested is set when --address-index named the address.
	requested bool
	// balance is the chosen address's balance; zero when no address of the searched types holds coins.
	balance uint64
	// otherFunded and otherBalance count the other addresses of the searched types that hold coins. A
	// run spends one address, so their coins sit idle.
	otherFunded  int
	otherBalance uint64
	// stranded is what the wallet holds on the same keys' other address forms (P2PKH, P2SH), which
	// the run cannot spend.
	stranded uint64
}

// balanceBatchSize keeps each GetBalancesByAddresses request a modest size.
const balanceBatchSize = 1000

// chooseKeys picks the address the run spends. With --address-index it is that receive address of the
// wallet's first key type. Otherwise it is the wallet's address of the run's key types holding the most
// coins, searched as far as the wallet daemon scans; and when none holds any, the first address of the
// first key type qdagwallet hands out, for the user to fund.
//
// Rothschild used to default to receive index 0, which qdagwallet never hands out (new-address starts
// at 1), so a run on a funded wallet found nothing to spend.
func chooseKeys(source balanceSource, w *wallet, requestedIndex *uint32) (*runKeys, selection, error) {
	if requestedIndex != nil {
		location := keyLocation{keychain: libqdagwallet.ExternalKeychain, index: *requestedIndex}
		k, err := w.keysAt(w.kinds[0], location)
		return k, selection{kind: w.kinds[0], location: location, searched: w.kinds[:1], requested: true}, err
	}

	candidates, err := w.candidates()
	if err != nil {
		return nil, selection{}, err
	}
	addresses := make([]string, 0, 3*len(candidates))
	for _, candidate := range candidates {
		addresses = append(addresses, candidate.spendable.String())
		for _, other := range candidate.otherForms {
			addresses = append(addresses, other.String())
		}
	}
	balances, err := fetchBalances(source, addresses)
	if err != nil {
		return nil, selection{}, err
	}

	chosen := selection{kind: w.kinds[0], location: w.defaultLocation(), searched: w.kinds}
	best := -1
	for i, candidate := range candidates {
		balance := balances[candidate.spendable.String()]
		if balance > 0 {
			chosen.otherFunded++
			chosen.otherBalance += balance
			if best < 0 || balance > chosen.balance {
				best = i
				chosen.balance = balance
			}
		}
		for _, other := range candidate.otherForms {
			chosen.stranded += balances[other.String()]
		}
	}
	if best >= 0 {
		chosen.kind = candidates[best].kind
		chosen.location = candidates[best].location
		chosen.otherFunded--
		chosen.otherBalance -= chosen.balance
	}

	k, err := w.keysAt(chosen.kind, chosen.location)
	return k, chosen, err
}

func fetchBalances(source balanceSource, addresses []string) (map[string]uint64, error) {
	balances := make(map[string]uint64, len(addresses))
	for start := 0; start < len(addresses); start += balanceBatchSize {
		batch := addresses[start:min(start+balanceBatchSize, len(addresses))]
		response, err := source.GetBalancesByAddresses(batch)
		if err != nil {
			return nil, errors.Wrap(err, "GetBalancesByAddresses (is the node running with --utxoindex?)")
		}
		for _, entry := range response.Entries {
			balances[entry.Address] += entry.Balance
		}
	}
	return balances, nil
}
