package rpccontext

import (
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/utxoindex"
)

// addressBalancesTTL is how long the balances are kept once they were added up. Reading the whole index takes seconds,
// so clients share one reading, and the pages a client asks for belong to the same list.
const addressBalancesTTL = time.Minute

// AddressBalances is every script's balance at one moment, highest first
type AddressBalances struct {
	Balances         []*utxoindex.ScriptBalance
	Types            []*appmessage.RPCAddressTypeSummary
	CirculatingSompi uint64
	Time             time.Time
}

// addressBalancesCache keeps the last balances. Its lock is held while they are added up, so that clients that ask
// at the same time wait for one reading of the index instead of each starting their own.
type addressBalancesCache struct {
	mutex    sync.Mutex
	balances *AddressBalances
}

// AddressBalances returns the balances of all addresses, which are up to a minute old.
func (ctx *Context) AddressBalances() (*AddressBalances, error) {
	cache := &ctx.addressBalances
	cache.mutex.Lock()
	defer cache.mutex.Unlock()
	if cache.balances != nil && time.Since(cache.balances.Time) < addressBalancesTTL {
		return cache.balances, nil
	}

	now := time.Now()
	scriptBalances, err := ctx.UTXOIndex.Balances(ctx.IsStopping.Load)
	if err != nil {
		return nil, err
	}
	balances := &AddressBalances{Balances: scriptBalances, Time: now}
	typeSummaries := make(map[txscript.ScriptClass]*appmessage.RPCAddressTypeSummary)
	for _, balance := range scriptBalances {
		// An error means that the script does not parse. Its class is nonstandard then.
		class, _, _ := txscript.ExtractScriptPubKeyAddress(balance.ScriptPublicKey, ctx.Config.ActiveNetParams)
		summary, ok := typeSummaries[class]
		if !ok {
			summary = &appmessage.RPCAddressTypeSummary{ScriptPublicKeyType: class.String()}
			typeSummaries[class] = summary
			balances.Types = append(balances.Types, summary)
		}
		summary.AddressCount++
		summary.Balance += balance.Balance
		balances.CirculatingSompi += balance.Balance
	}
	cache.balances = balances

	// The list of a large network is worth hundreds of megabytes, which nobody may ask for again.
	time.AfterFunc(addressBalancesTTL, func() {
		cache.mutex.Lock()
		defer cache.mutex.Unlock()
		if cache.balances == balances {
			cache.balances = nil
		}
	})
	return balances, nil
}
