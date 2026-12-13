package main

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
	"github.com/pkg/errors"
)

// submitOutcome is what a submission's result means for the coins it spent.
type submitOutcome uint8

const (
	// outcomeAccepted: the node took the transaction into its mempool.
	outcomeAccepted submitOutcome = iota
	// outcomeDuplicate: the node already has it, from an earlier submission whose reply was lost.
	outcomeDuplicate
	// outcomeSpent: an input is spent by another mempool transaction, most likely our own earlier
	// submission. The coins stay pending until that one is accepted or the pending timeout passes.
	outcomeSpent
	// outcomeImmature: an input is younger than the node's minimum age. That node's virtual is
	// behind the one we track, or its --input-min-age-daa is higher than ours.
	outcomeImmature
	// outcomeMissing: an input is not in the node's UTXO set: spent and accepted, or reorged away.
	outcomeMissing
	// outcomeRateLimited: the compound transaction rate limit, which this tool's shapes avoid.
	outcomeRateLimited
	// outcomeFee: fee, dust, spam, mass or standardness: the flags build transactions the node
	// refuses.
	outcomeFee
	// outcomeOtherRejection: any other rule.
	outcomeOtherRejection
	// outcomeTransport: no answer. The transaction may or may not have reached the mempool.
	outcomeTransport

	outcomeCount
)

var outcomeNames = [outcomeCount]string{
	"accepted", "duplicate", "spent", "immature", "missing", "ratelimited", "fee", "other", "transport",
}

// classifySubmitError maps a SubmitTransaction error to its outcome. Rothschild panicked on anything
// but four strings it chose to ignore, so one refused transaction ended a stress run.
func classifySubmitError(err error) submitOutcome {
	if err == nil {
		return outcomeAccepted
	}
	if !errors.Is(err, rpcclient.ErrRPC) {
		return outcomeTransport
	}
	message := err.Error()
	contains := func(substrings ...string) bool {
		for _, substring := range substrings {
			if strings.Contains(message, substring) {
				return true
			}
		}
		return false
	}
	switch {
	case contains("is already in the mempool"):
		return outcomeDuplicate
	case contains("already spent by transaction", "double spending"):
		return outcomeSpent
	case contains("accepts and relays only from", "spends an immature UTXO", "is immature"):
		return outcomeImmature
	case contains("not in the virtual UTXO set", "is an orphan", "missing outpoint", "missing UTXO"):
		return outcomeMissing
	case contains("rate limit"):
		return outcomeRateLimited
	case contains("under the required amount", "is dust", "spam", "mass", "not standard", "non-standard"):
		return outcomeFee
	default:
		return outcomeOtherRejection
	}
}

type generatorStats struct {
	outcomes     [outcomeCount]atomic.Uint64
	submitted    atomic.Uint64 // transactions the node took: accepted or duplicate
	splits       atomic.Uint64
	starved      atomic.Uint64 // tokens with no ready coin
	behind       atomic.Uint64 // tokens no worker was free to take
	tooSmall     atomic.Uint64
	buildErrors  atomic.Uint64
	submitNanos  atomic.Int64
	feesPaid     atomic.Uint64
	attemptCount atomic.Uint64
}

type generator struct {
	cfg     *configFlags
	pool    *coinPool
	builder *txBuilder
	stats   generatorStats

	stop     chan struct{}
	stopOnce sync.Once
	// loggedRejections limits how many rejections of each kind are logged in full.
	loggedRejections [outcomeCount]atomic.Uint64
}

func newGenerator(cfg *configFlags, pool *coinPool, builder *txBuilder) *generator {
	return &generator{
		cfg:     cfg,
		pool:    pool,
		builder: builder,
		stop:    make(chan struct{}),
	}
}

func (g *generator) requestStop() {
	g.stopOnce.Do(func() { close(g.stop) })
}

// pace issues tokens at the target rate. A token no worker is free to take is dropped and counted as
// behind instead of being queued, so a slow stretch does not turn into a burst afterwards.
func (g *generator) pace(tokens chan<- struct{}) {
	const tick = 10 * time.Millisecond
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	start := time.Now()
	issued := uint64(0)
	for {
		select {
		case <-g.stop:
			return
		case now := <-ticker.C:
			owed := uint64(now.Sub(start).Seconds() * g.cfg.targetTPS)
			for ; issued < owed; issued++ {
				select {
				case tokens <- struct{}{}:
				default:
					g.stats.behind.Add(1)
				}
			}
		}
	}
}

// work submits one transaction per token (or back to back when tokens is nil) through its own RPC
// client. Clients are not shared: rpcclient matches a SubmitTransaction reply to its request by
// skipping replies with another transaction ID, so concurrent submissions on one client discard each
// other's replies and time out.
func (g *generator) work(client *rpcclient.RPCClient, server string, tokens <-chan struct{}, seed uint64) {
	rng := rand.New(rand.NewPCG(seed, uint64(time.Now().UnixNano())))
	for {
		if tokens != nil {
			select {
			case <-g.stop:
				return
			case <-tokens:
			}
		} else {
			select {
			case <-g.stop:
				return
			default:
			}
		}

		if !g.submitOne(client, server, rng) && tokens == nil {
			// Unlimited rate and nothing to spend: wait for coins instead of spinning.
			select {
			case <-g.stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
}

// submitOne builds and submits one transaction. It returns false when there was no coin to spend.
func (g *generator) submitOne(client *rpcclient.RPCClient, server string, rng *rand.Rand) bool {
	now := time.Now()
	coins := g.pool.take(g.cfg.Inputs, now)
	if len(coins) == 0 {
		g.stats.starved.Add(1)
		return false
	}

	split := uint64(g.pool.size()) < g.cfg.UTXOPool
	tx, kind, fee, err := g.builder.build(coins, split, rng)
	if err != nil {
		if errors.Is(err, errCoinsTooSmall) {
			g.stats.tooSmall.Add(1)
			g.pool.drop(coins)
			return true
		}
		g.stats.buildErrors.Add(1)
		log.Errorf("Building a transaction failed: %+v", err)
		g.pool.release(coins, 0)
		return true
	}

	transactionID := consensushashing.TransactionID(tx).String()
	start := time.Now()
	_, err = client.SubmitTransaction(appmessage.DomainTransactionToRPCTransaction(tx), transactionID, false)
	g.stats.submitNanos.Add(int64(time.Since(start)))
	g.stats.attemptCount.Add(1)

	outcome := classifySubmitError(err)
	g.stats.outcomes[outcome].Add(1)
	switch outcome {
	case outcomeAccepted, outcomeDuplicate:
		g.pool.submitted(coins, time.Now())
		g.stats.submitted.Add(1)
		g.stats.feesPaid.Add(fee)
		if kind == txSplit {
			g.stats.splits.Add(1)
		}
		log.Debugf("Submitted %s to %s: %d inputs, %d outputs, fee %d", transactionID, server,
			len(tx.Inputs), len(tx.Outputs), fee)
		if g.cfg.MaxTransactions > 0 && g.stats.submitted.Load() >= g.cfg.MaxTransactions {
			g.requestStop()
		}
	case outcomeSpent, outcomeTransport:
		// The coins are spent, or may be. A UTXOsChanged notification or snapshot removes them once
		// the spender is accepted; the pending timeout gives them back if it never is.
		g.pool.submitted(coins, time.Now())
	case outcomeMissing:
		g.pool.drop(coins)
	case outcomeImmature:
		g.pool.release(coins, max(g.cfg.AgeMarginDAA, 10))
	case outcomeRateLimited:
		g.pool.release(coins, g.daaUnitsIn(time.Minute))
	default:
		g.pool.release(coins, g.daaUnitsIn(10*time.Second))
	}
	if outcome != outcomeAccepted {
		g.logRejection(outcome, transactionID, server, err)
	}
	return true
}

func (g *generator) daaUnitsIn(duration time.Duration) uint64 {
	blockTime := g.cfg.NetParams().TargetTimePerBlock
	if blockTime <= 0 {
		return uint64(duration.Seconds())
	}
	return uint64(duration / blockTime)
}

// logRejection logs the first few rejections of each kind in full, then every thousandth; the counts
// are in the periodic statistics either way.
func (g *generator) logRejection(outcome submitOutcome, transactionID, server string, err error) {
	n := g.loggedRejections[outcome].Add(1)
	if n > 5 && n%1000 != 0 {
		return
	}
	logf := log.Warnf
	switch outcome {
	case outcomeDuplicate, outcomeSpent:
		logf = log.Debugf
	case outcomeFee, outcomeOtherRejection:
		logf = log.Errorf
	}
	logf("Transaction %s %s at %s (#%d of its kind): %s", transactionID, outcomeNames[outcome], server, n, err)
	if outcome == outcomeImmature && n == 1 {
		log.Warnf("A node refused a coin as too young. Raise --age-margin-daa if its virtual lags, or set " +
			"--input-min-age-daa to the nodes' value")
	}
}

type statsSnapshot struct {
	at        time.Time
	outcomes  [outcomeCount]uint64
	submitted uint64
	splits    uint64
	attempts  uint64
	submitNs  int64
	fees      uint64
	pool      poolCounts
}

func (g *generator) snapshot() statsSnapshot {
	s := statsSnapshot{
		at:        time.Now(),
		submitted: g.stats.submitted.Load(),
		splits:    g.stats.splits.Load(),
		attempts:  g.stats.attemptCount.Load(),
		submitNs:  g.stats.submitNanos.Load(),
		fees:      g.stats.feesPaid.Load(),
		pool:      g.pool.counts(),
	}
	for i := range s.outcomes {
		s.outcomes[i] = g.stats.outcomes[i].Load()
	}
	return s
}

func (g *generator) logStats(previous, current statsSnapshot) {
	seconds := current.at.Sub(previous.at).Seconds()
	if seconds <= 0 {
		return
	}
	rate := func(now, before uint64) float64 { return float64(now-before) / seconds }

	target := "unlimited"
	if g.cfg.targetTPS > 0 {
		target = fmt.Sprintf("%.1f", g.cfg.targetTPS)
	}
	submitLatency := time.Duration(0)
	if attempts := current.attempts - previous.attempts; attempts > 0 {
		submitLatency = time.Duration((current.submitNs - previous.submitNs) / int64(attempts))
	}
	acceptLatency := time.Duration(0)
	if accepted := current.pool.accepted - previous.pool.accepted; accepted > 0 {
		acceptLatency = (current.pool.acceptLatencySum - previous.pool.acceptLatencySum) / time.Duration(accepted)
	}

	var rejections []string
	for i := outcomeDuplicate; i < outcomeCount; i++ {
		if delta := current.outcomes[i] - previous.outcomes[i]; delta > 0 {
			rejections = append(rejections, fmt.Sprintf("%s=%d", outcomeNames[i], delta))
		}
	}
	rejected := "none"
	if len(rejections) > 0 {
		rejected = strings.Join(rejections, " ")
	}

	log.Infof("Submitted %.1f tx/s (target %s, %d splits), accepted %.1f inputs/s, submit %s, accept %s | "+
		"not submitted: %s | starved %d, behind %d",
		rate(current.submitted, previous.submitted), target, current.splits-previous.splits,
		rate(current.pool.accepted, previous.pool.accepted),
		submitLatency.Round(time.Millisecond), acceptLatency.Round(100*time.Millisecond),
		rejected, g.stats.starved.Swap(0), g.stats.behind.Swap(0))

	pool := current.pool
	nextReady := ""
	if pool.ready == 0 && pool.nextReadyAt > pool.virtualDAAScore {
		nextReady = fmt.Sprintf(", next ready in %d DAA", pool.nextReadyAt-pool.virtualDAAScore)
	}
	log.Infof("Coins %d of %d target (ready %d, maturing %d, pending %d%s), %.8f QDAG, virtual DAA %d | "+
		"total submitted %d, fees %.8f QDAG, dust dropped %d, vanished %d, pending expired %d",
		pool.total, g.cfg.UTXOPool, pool.ready, pool.maturing, pool.pending, nextReady,
		float64(pool.value)/constants.SompiPerQuantumDAG, pool.virtualDAAScore,
		current.submitted, float64(current.fees)/constants.SompiPerQuantumDAG,
		pool.dustDropped+g.stats.tooSmall.Load(), pool.vanished, pool.expiredPending)
}
