package main

import (
	"container/heap"
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionid"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/pkg/errors"
)

// removedRetention is how long the pool remembers a coin the node reported spent. It only has to
// outlast a UTXO snapshot that was fetched before the report, and a fetch gives up after the RPC
// client's one-minute timeout. At a high rate this map holds every coin spent in the window, so it is
// kept no longer than that.
const removedRetention = 2 * time.Minute

type coinState uint8

const (
	// coinMaturing is a coin younger than the input minimum age: the mempool would refuse it.
	coinMaturing coinState = iota
	// coinReady may be spent now.
	coinReady
	// coinPending was handed to a worker, or spent by a transaction that is not accepted yet.
	coinPending
	// coinGone is no longer in the pool.
	coinGone
)

type coin struct {
	outpoint externalapi.DomainOutpoint
	entry    externalapi.UTXOEntry

	// readyAt is the virtual DAA score from which the coin is spent; it only grows.
	readyAt uint64
	// seenAt is when the pool first learned of the coin.
	seenAt time.Time
	// pendingSince is when the coin was handed out, then when its transaction was submitted.
	pendingSince time.Time

	state     coinState
	heapIndex int
}

// coinPool is the set of this key's coins and where each one stands.
//
// Rothschild kept a map it refreshed only when it ran dry. After a successful submission it put the
// spent coins straight back into that map, so the next tick spent them again; the node refused the
// double spend and rothschild swallowed the error. It also called a coin spendable 10 DAA score units
// after it was accepted, and this node's mempool refuses any input younger than --input-min-age-daa
// (1000 by default) and any spend of an unconfirmed output. Here a spent coin stays pending until the
// node reports it gone, change is learned from UTXOsChanged notifications, and a coin is handed out
// only once virtual has passed its minimum age.
type coinPool struct {
	mu sync.Mutex

	coins    map[externalapi.DomainOutpoint]*coin
	maturing coinHeap
	ready    []*coin
	// removed holds coins the node reported spent, so that a UTXO snapshot taken before the report
	// does not bring them back.
	removed map[externalapi.DomainOutpoint]time.Time

	virtualDAAScore  uint64
	minAgeDAA        uint64
	coinbaseMaturity uint64
	minUsable        uint64

	accepted          uint64
	acceptLatencySum  time.Duration
	dustDropped       uint64
	vanished          uint64
	expiredPending    uint64
	lastPendingExpiry time.Time
}

// newCoinPool returns an empty pool. minAgeDAA is how far past its block's DAA score a coin must be
// before it is spent (the node's minimum plus any margin); coins worth less than minUsable are never
// handed out.
func newCoinPool(minAgeDAA, coinbaseMaturity, minUsable uint64) *coinPool {
	return &coinPool{
		coins:            make(map[externalapi.DomainOutpoint]*coin),
		removed:          make(map[externalapi.DomainOutpoint]time.Time),
		minAgeDAA:        minAgeDAA,
		coinbaseMaturity: coinbaseMaturity,
		minUsable:        minUsable,
	}
}

// readyAtFor returns the first virtual DAA score at which the node's mempool accepts a spend of a coin
// accepted at blockDAAScore. The mempool refuses while virtual < blockDAAScore + minimum age (+ coinbase
// maturity); one unit more covers virtual moving between our read and the node's check, as qdagwallet
// does.
func (p *coinPool) readyAtFor(entry externalapi.UTXOEntry) uint64 {
	readyAt := entry.BlockDAAScore() + p.minAgeDAA + 1
	if entry.IsCoinbase() {
		readyAt += p.coinbaseMaturity
	}
	return readyAt
}

func (p *coinPool) setVirtualDAAScore(score uint64) {
	p.mu.Lock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "pool.setVirtualDAAScore.p.mu.Lock")
	defer _lockTiming1()
	defer p.mu.Unlock()
	p.virtualDAAScore = score
	p.promoteLocked()
}

func (p *coinPool) promoteLocked() {
	for p.maturing.Len() > 0 && p.maturing[0].readyAt <= p.virtualDAAScore {
		c := heap.Pop(&p.maturing).(*coin)
		c.state = coinReady
		p.ready = append(p.ready, c)
	}
}

// add learns of a coin. A coin the pool already holds, or that the node recently reported spent, is
// ignored. A coin not yet accepted by a block has no age and is never added.
func (p *coinPool) add(outpoint externalapi.DomainOutpoint, entry externalapi.UTXOEntry, now time.Time) {
	p.mu.Lock()
	_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "pool.add.p.mu.Lock")
	defer _lockTiming2()
	defer p.mu.Unlock()
	p.addLocked(outpoint, entry, now)
}

func (p *coinPool) addLocked(outpoint externalapi.DomainOutpoint, entry externalapi.UTXOEntry, now time.Time) {
	if entry.BlockDAAScore() == 0 || entry.BlockDAAScore() == constants.UnacceptedDAAScore {
		return
	}
	if _, ok := p.coins[outpoint]; ok {
		return
	}
	if _, ok := p.removed[outpoint]; ok {
		return
	}
	c := &coin{
		outpoint: outpoint,
		entry:    entry,
		readyAt:  p.readyAtFor(entry),
		seenAt:   now,
		state:    coinMaturing,
	}
	p.coins[outpoint] = c
	heap.Push(&p.maturing, c)
	p.promoteLocked()
}

// remove forgets a coin the node reports spent. If it was ours in flight, its transaction was
// accepted.
func (p *coinPool) remove(outpoint externalapi.DomainOutpoint, now time.Time) {
	p.mu.Lock()
	_lockTiming3 := logger.LogAndMeasureExecutionTime(log, "pool.remove.p.mu.Lock")
	defer _lockTiming3()
	defer p.mu.Unlock()
	p.removed[outpoint] = now
	c, ok := p.coins[outpoint]
	if !ok {
		return
	}
	if c.state == coinPending {
		p.accepted++
		p.acceptLatencySum += now.Sub(c.pendingSince)
	}
	p.deleteLocked(c)
}

func (p *coinPool) deleteLocked(c *coin) {
	delete(p.coins, c.outpoint)
	if c.state == coinMaturing && c.heapIndex >= 0 {
		heap.Remove(&p.maturing, c.heapIndex)
	}
	// A ready coin stays in p.ready and is skipped when taken.
	c.state = coinGone
	c.heapIndex = -1
}

// take hands out up to n ready coins, marking them pending. Coins too small to pay for anything are
// dropped on the way.
func (p *coinPool) take(n int, now time.Time) []*coin {
	p.mu.Lock()
	_lockTiming4 := logger.LogAndMeasureExecutionTime(log, "pool.take.p.mu.Lock")
	defer _lockTiming4()
	defer p.mu.Unlock()
	taken := make([]*coin, 0, n)
	for len(taken) < n && len(p.ready) > 0 {
		c := p.ready[0]
		p.ready[0] = nil
		p.ready = p.ready[1:]
		if p.coins[c.outpoint] != c || c.state != coinReady {
			continue
		}
		if c.entry.Amount() < p.minUsable {
			p.dustDropped++
			p.deleteLocked(c)
			continue
		}
		c.state = coinPending
		c.pendingSince = now
		taken = append(taken, c)
	}
	if len(p.ready) == 0 {
		p.ready = nil // release the backing array the queue walked off
	}
	return taken
}

// submitted records that coins were spent by a transaction the node may have accepted.
func (p *coinPool) submitted(coins []*coin, now time.Time) {
	p.mu.Lock()
	_lockTiming5 := logger.LogAndMeasureExecutionTime(log, "pool.submitted.p.mu.Lock")
	defer _lockTiming5()
	defer p.mu.Unlock()
	for _, c := range coins {
		if p.coins[c.outpoint] == c {
			c.pendingSince = now
		}
	}
}

// release gives coins back, spendable from delayDAA units after the current virtual DAA score.
func (p *coinPool) release(coins []*coin, delayDAA uint64) {
	p.mu.Lock()
	_lockTiming6 := logger.LogAndMeasureExecutionTime(log, "pool.release.p.mu.Lock")
	defer _lockTiming6()
	defer p.mu.Unlock()
	for _, c := range coins {
		p.releaseLocked(c, p.virtualDAAScore+delayDAA)
	}
	p.promoteLocked()
}

func (p *coinPool) releaseLocked(c *coin, readyAt uint64) {
	if p.coins[c.outpoint] != c || c.state != coinPending {
		return
	}
	c.readyAt = max(c.readyAt, readyAt)
	c.state = coinMaturing
	heap.Push(&p.maturing, c)
}

// drop forgets coins the node says do not exist. A later snapshot brings back any that do.
func (p *coinPool) drop(coins []*coin) {
	p.mu.Lock()
	_lockTiming7 := logger.LogAndMeasureExecutionTime(log, "pool.drop.p.mu.Lock")
	defer _lockTiming7()
	defer p.mu.Unlock()
	for _, c := range coins {
		if p.coins[c.outpoint] == c {
			p.deleteLocked(c)
		}
	}
}

// expirePending gives back coins whose transaction was not accepted within timeout: the mempool
// expired it, or it never got there. The node still holds the coin, or a snapshot would have removed
// it, so spending it again is safe.
func (p *coinPool) expirePending(now time.Time, timeout time.Duration) int {
	p.mu.Lock()
	_lockTiming8 := logger.LogAndMeasureExecutionTime(log, "pool.expirePending.p.mu.Lock")
	defer _lockTiming8()
	defer p.mu.Unlock()
	expired := 0
	for _, c := range p.coins {
		if c.state == coinPending && now.Sub(c.pendingSince) > timeout {
			p.releaseLocked(c, p.virtualDAAScore)
			expired++
		}
	}
	if expired > 0 {
		p.expiredPending += uint64(expired)
		p.lastPendingExpiry = now
		p.promoteLocked()
	}
	for outpoint, removedAt := range p.removed {
		if now.Sub(removedAt) > removedRetention {
			delete(p.removed, outpoint)
		}
	}
	return expired
}

// applySnapshot reconciles the pool with a full UTXO set fetched starting at fetchStart. Coins it does
// not hold are added. Coins the pool learned of before fetchStart and the node no longer holds are
// gone: spent by an accepted transaction if pending, otherwise reorged away.
func (p *coinPool) applySnapshot(entries []*appmessage.UTXOsByAddressesEntry, fetchStart, now time.Time) error {
	inSnapshot := make(map[externalapi.DomainOutpoint]struct{}, len(entries))
	type parsed struct {
		outpoint externalapi.DomainOutpoint
		entry    externalapi.UTXOEntry
	}
	parsedEntries := make([]parsed, 0, len(entries))
	for _, rpcEntry := range entries {
		outpoint, entry, err := parseUTXOsByAddressesEntry(rpcEntry)
		if err != nil {
			return err
		}
		inSnapshot[outpoint] = struct{}{}
		parsedEntries = append(parsedEntries, parsed{outpoint, entry})
	}

	p.mu.Lock()
	_lockTiming9 := logger.LogAndMeasureExecutionTime(log, "pool.applySnapshot.p.mu.Lock")
	defer _lockTiming9()
	defer p.mu.Unlock()
	for _, c := range p.coins {
		if _, ok := inSnapshot[c.outpoint]; ok || !c.seenAt.Before(fetchStart) {
			continue
		}
		if c.state == coinPending {
			p.accepted++
			p.acceptLatencySum += now.Sub(c.pendingSince)
		} else {
			p.vanished++
		}
		p.deleteLocked(c)
	}
	for _, pe := range parsedEntries {
		if removedAt, ok := p.removed[pe.outpoint]; ok && !removedAt.Before(fetchStart) {
			continue
		}
		delete(p.removed, pe.outpoint)
		p.addLocked(pe.outpoint, pe.entry, now)
	}
	return nil
}

func (p *coinPool) applyNotification(notification *appmessage.UTXOsChangedNotificationMessage, now time.Time) error {
	for _, removed := range notification.Removed {
		outpoint, err := parseRPCOutpoint(removed.Outpoint)
		if err != nil {
			return err
		}
		p.remove(outpoint, now)
	}
	for _, added := range notification.Added {
		outpoint, entry, err := parseUTXOsByAddressesEntry(added)
		if err != nil {
			return err
		}
		p.add(outpoint, entry, now)
	}
	return nil
}

type poolCounts struct {
	ready, maturing, pending int
	total                    int
	value                    uint64
	nextReadyAt              uint64
	virtualDAAScore          uint64
	accepted                 uint64
	acceptLatencySum         time.Duration
	dustDropped              uint64
	vanished                 uint64
	expiredPending           uint64
}

func (p *coinPool) counts() poolCounts {
	p.mu.Lock()
	_lockTiming10 := logger.LogAndMeasureExecutionTime(log, "pool.counts.p.mu.Lock")
	defer _lockTiming10()
	defer p.mu.Unlock()
	counts := poolCounts{
		total:            len(p.coins),
		virtualDAAScore:  p.virtualDAAScore,
		accepted:         p.accepted,
		acceptLatencySum: p.acceptLatencySum,
		dustDropped:      p.dustDropped,
		vanished:         p.vanished,
		expiredPending:   p.expiredPending,
	}
	for _, c := range p.coins {
		counts.value += c.entry.Amount()
		switch c.state {
		case coinReady:
			counts.ready++
		case coinMaturing:
			counts.maturing++
		case coinPending:
			counts.pending++
		}
	}
	if p.maturing.Len() > 0 {
		counts.nextReadyAt = p.maturing[0].readyAt
	}
	return counts
}

// size is the number of coins the pool holds in any state.
func (p *coinPool) size() int {
	p.mu.Lock()
	_lockTiming11 := logger.LogAndMeasureExecutionTime(log, "pool.size.p.mu.Lock")
	defer _lockTiming11()
	defer p.mu.Unlock()
	return len(p.coins)
}

func parseRPCOutpoint(rpcOutpoint *appmessage.RPCOutpoint) (externalapi.DomainOutpoint, error) {
	if rpcOutpoint == nil {
		return externalapi.DomainOutpoint{}, errors.New("UTXO entry without an outpoint")
	}
	transactionID, err := transactionid.FromString(rpcOutpoint.TransactionID)
	if err != nil {
		return externalapi.DomainOutpoint{}, errors.Wrapf(err, "outpoint transaction ID %q", rpcOutpoint.TransactionID)
	}
	return externalapi.DomainOutpoint{TransactionID: *transactionID, Index: rpcOutpoint.Index}, nil
}

func parseUTXOsByAddressesEntry(rpcEntry *appmessage.UTXOsByAddressesEntry) (
	externalapi.DomainOutpoint, externalapi.UTXOEntry, error,
) {
	outpoint, err := parseRPCOutpoint(rpcEntry.Outpoint)
	if err != nil {
		return externalapi.DomainOutpoint{}, nil, err
	}
	if rpcEntry.UTXOEntry == nil || rpcEntry.UTXOEntry.ScriptPublicKey == nil {
		return externalapi.DomainOutpoint{}, nil, errors.Errorf("UTXO entry %s:%d without its output",
			rpcEntry.Outpoint.TransactionID, rpcEntry.Outpoint.Index)
	}
	entry, err := appmessage.RPCUTXOEntryToUTXOEntry(rpcEntry.UTXOEntry)
	if err != nil {
		return externalapi.DomainOutpoint{}, nil, err
	}
	return outpoint, entry, nil
}

// coinHeap orders maturing coins by the DAA score they become spendable at.
type coinHeap []*coin

func (h coinHeap) Len() int           { return len(h) }
func (h coinHeap) Less(i, j int) bool { return h[i].readyAt < h[j].readyAt }
func (h coinHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIndex = i
	h[j].heapIndex = j
}

func (h *coinHeap) Push(x any) {
	c := x.(*coin)
	c.heapIndex = len(*h)
	*h = append(*h, c)
}

func (h *coinHeap) Pop() any {
	old := *h
	n := len(old)
	c := old[n-1]
	old[n-1] = nil
	c.heapIndex = -1
	*h = old[:n-1]
	return c
}
