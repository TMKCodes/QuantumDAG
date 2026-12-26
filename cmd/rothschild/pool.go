package main

import (
	"container/heap"
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionid"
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
	// maxCoins is the most coins the pool holds, in any state; 0 is no limit. A run that pays itself
	// adds a coin to its address with every payment, so without a limit the pool grows for as long as
	// the run lasts. Coins that do not fit stay on the node, and refreshPool loads them when there is
	// room.
	maxCoins int

	accepted          uint64
	acceptLatencySum  time.Duration
	dustDropped       uint64
	vanished          uint64
	expiredPending    uint64
	lastPendingExpiry time.Time
}

// newCoinPool returns an empty pool. minAgeDAA is how far past its block's DAA score a coin must be
// before it is spent (the node's minimum plus any margin); coins worth less than minUsable are not
// kept; and the pool holds at most maxCoins coins (0 is no limit).
func newCoinPool(minAgeDAA, coinbaseMaturity, minUsable uint64, maxCoins int) *coinPool {
	return &coinPool{
		coins:            make(map[externalapi.DomainOutpoint]*coin),
		removed:          make(map[externalapi.DomainOutpoint]time.Time),
		minAgeDAA:        minAgeDAA,
		coinbaseMaturity: coinbaseMaturity,
		minUsable:        minUsable,
		maxCoins:         maxCoins,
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
// ignored. A coin not yet accepted by a block has no age and is never added. Neither is a coin too
// small to pay for anything, nor any coin while the pool is full.
func (p *coinPool) add(outpoint externalapi.DomainOutpoint, entry externalapi.UTXOEntry, now time.Time) {
	p.mu.Lock()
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
	if entry.Amount() < p.minUsable {
		p.dustDropped++
		return
	}
	if p.fullLocked() {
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

// take hands out up to n ready coins, marking them pending.
func (p *coinPool) take(n int, now time.Time) []*coin {
	p.mu.Lock()
	defer p.mu.Unlock()
	taken := make([]*coin, 0, n)
	for len(taken) < n && len(p.ready) > 0 {
		c := p.ready[0]
		p.ready[0] = nil
		p.ready = p.ready[1:]
		if p.coins[c.outpoint] != c || c.state != coinReady {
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
	defer p.mu.Unlock()
	for _, c := range coins {
		if p.coins[c.outpoint] == c {
			p.deleteLocked(c)
		}
	}
}

// expirePending gives back coins whose transaction was not accepted within timeout: the mempool
// expired it, or it never got there. Spending it again is safe: if the node no longer holds the coin,
// it refuses the transaction and the coin is dropped.
func (p *coinPool) expirePending(now time.Time, timeout time.Duration) int {
	p.mu.Lock()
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

// applySnapshot reconciles the pool with coins fetched starting at fetchStart. Coins it does not hold
// are added while there is room. When complete is set, entries are all the coins the node holds, and
// coins the pool learned of before fetchStart that are not among them are gone: spent by an accepted
// transaction if pending, otherwise reorged away. A partial snapshot says nothing about the coins it
// leaves out.
func (p *coinPool) applySnapshot(entries []*appmessage.UTXOsByAddressesEntry, complete bool, fetchStart, now time.Time) error {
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
	defer p.mu.Unlock()
	for _, c := range p.coins {
		if !complete {
			break
		}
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
	defer p.mu.Unlock()
	return len(p.coins)
}

// full reports whether the pool holds as many coins as it may.
func (p *coinPool) full() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fullLocked()
}

func (p *coinPool) fullLocked() bool {
	return p.maxCoins > 0 && len(p.coins) >= p.maxCoins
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
