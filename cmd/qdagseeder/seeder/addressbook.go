package seeder

import (
	"encoding/json"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/addressmanager"
	"github.com/pkg/errors"
)

const (
	// goodPeriod is how long after its last answer a node may still be served.
	goodPeriod = time.Hour
	// maxGoodFailures is how many probes in a row a served node may miss. One miss is often the node
	// being full or restarting.
	maxGoodFailures = 1

	// A node that does not answer is probed again after retryPeriod, doubling up to maxRetryPeriod, or up
	// to maxKnownRetryPeriod for a node that has answered before. The latter also bounds how long serving
	// takes to recover after the seeder itself was offline.
	retryPeriod         = 5 * time.Minute
	maxRetryPeriod      = 6 * time.Hour
	maxKnownRetryPeriod = 30 * time.Minute
	// expiryPeriod is how long a node may go without answering before it is forgotten.
	expiryPeriod = 3 * 24 * time.Hour

	// Peers send whatever addresses they like, so the book is bounded in total and per IP.
	maxAddresses  = 50_000
	maxPortsPerIP = 3

	// maxPerGroup is how many nodes of one network group (an IPv4 /16 or an IPv6 /32) an answer holds
	// while there are others to give, so that one operator with many addresses cannot fill it.
	maxPerGroup = 2

	// goodCachePeriod is how long the list of nodes to serve is reused, so that a flood of queries does
	// not walk the whole book for each.
	goodCachePeriod = time.Second
)

type address = netip.AddrPort

// newAddress returns the address of ip and port in one form for each IP: an IPv4 address that came as an
// IPv4-mapped IPv6 one is the same node.
func newAddress(ip netip.Addr, port uint16) address {
	return netip.AddrPortFrom(ip.Unmap().WithZone(""), port)
}

// node is what the book knows about an address. It is also the format of the address file.
type node struct {
	Address     address   `json:"address"`
	FirstSeen   time.Time `json:"firstSeen"`
	LastSuccess time.Time `json:"lastSuccess"`
	NextProbe   time.Time `json:"nextProbe"`
	Failures    int       `json:"failures"`
	UserAgent   string    `json:"userAgent,omitempty"`

	// probing is set while a worker has the address: the network adapter allows one connection to it.
	probing bool
}

func (n *node) isGood(now time.Time) bool {
	return !n.LastSuccess.IsZero() && now.Sub(n.LastSuccess) < goodPeriod && n.Failures <= maxGoodFailures
}

// addressBook holds the known nodes and picks those to probe and to serve.
type addressBook struct {
	defaultPort      uint16
	recheckPeriod    time.Duration
	acceptUnroutable bool
	serveLoopback    bool

	mu         sync.Mutex
	nodes      map[address]*node
	portsPerIP map[netip.Addr]int
	goodIPv4   []netip.Addr
	goodIPv6   []netip.Addr
	goodTime   time.Time
}

func newAddressBook(defaultPort uint16, recheckPeriod time.Duration, acceptUnroutable, serveLoopback bool) *addressBook {
	return &addressBook{
		defaultPort:      defaultPort,
		recheckPeriod:    recheckPeriod,
		acceptUnroutable: acceptUnroutable,
		serveLoopback:    serveLoopback,
		nodes:            make(map[address]*node),
		portsPerIP:       make(map[netip.Addr]int),
	}
}

func (b *addressBook) size() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.nodes)
}

func (b *addressBook) isRoutable(addr address) bool {
	if b.serveLoopback && addr.Addr().IsLoopback() {
		return true
	}
	return addressmanager.IsRoutable(appmessage.NewNetAddressIPPort(net.IP(addr.Addr().AsSlice()), addr.Port()), b.acceptUnroutable)
}

// isServable returns whether addr can be given to a node that asks for peers. Neither DNS nor the gRPC
// client carries a port: the node dials the network's default one.
func (b *addressBook) isServable(addr address) bool {
	return addr.Port() == b.defaultPort && b.isRoutable(addr)
}

// add records the addresses a peer sent and returns how many are new.
func (b *addressBook) add(addrs []address, now time.Time) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	added := 0
	for _, addr := range addrs {
		if !addr.IsValid() || addr.Port() == 0 || !b.isRoutable(addr) {
			continue
		}
		// Made-up ports must not keep out the one port that can be served.
		if addr.Port() != b.defaultPort && b.portsPerIP[addr.Addr()] >= maxPortsPerIP {
			continue
		}
		if _, ok := b.nodes[addr]; ok {
			continue
		}
		if len(b.nodes) >= maxAddresses {
			return added
		}
		b.insert(&node{Address: addr, FirstSeen: now})
		added++
	}
	return added
}

// addConfigured records a peer the operator gave. It may be unroutable, such as a node on the same machine:
// it is crawled for addresses but not served. A peer that is not answering is probed again right away.
func (b *addressBook) addConfigured(addr address, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, ok := b.nodes[addr]
	if !ok {
		b.insert(&node{Address: addr, FirstSeen: now})
		return
	}
	if n.Failures > 0 {
		n.NextProbe = now
	}
}

func (b *addressBook) insert(n *node) {
	b.nodes[n.Address] = n
	b.portsPerIP[n.Address.Addr()]++
}

func (b *addressBook) remove(n *node) {
	delete(b.nodes, n.Address)
	ip := n.Address.Addr()
	if b.portsPerIP[ip]--; b.portsPerIP[ip] <= 0 {
		delete(b.portsPerIP, ip)
	}
}

// takeDue returns up to count addresses whose next probe is due, the longest overdue first. An
// address is not taken again until markSuccess or markFailure reports the outcome.
func (b *addressBook) takeDue(now time.Time, count int) []address {
	b.mu.Lock()
	defer b.mu.Unlock()

	var due []*node
	for _, n := range b.nodes {
		if !n.probing && !n.NextProbe.After(now) {
			due = append(due, n)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		// A node that has answered goes before the ones peers only claim exist, or a flood of made-up
		// addresses would keep the real nodes from being rechecked in time.
		if answeredI, answeredJ := !due[i].LastSuccess.IsZero(), !due[j].LastSuccess.IsZero(); answeredI != answeredJ {
			return answeredI
		}
		return due[i].NextProbe.Before(due[j].NextProbe)
	})
	due = due[:min(len(due), count)]
	addrs := make([]address, len(due))
	for i, n := range due {
		addrs[i] = n.Address
		n.probing = true
	}
	return addrs
}

func (b *addressBook) markSuccess(addr address, userAgent string, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, ok := b.nodes[addr]
	if !ok {
		return
	}
	n.probing = false
	n.LastSuccess = now
	n.Failures = 0
	n.UserAgent = userAgent
	n.NextProbe = now.Add(b.recheckPeriod)
}

func (b *addressBook) markFailure(addr address, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, ok := b.nodes[addr]
	if !ok {
		return
	}
	n.probing = false
	n.Failures++
	delay := maxRetryPeriod
	if !n.LastSuccess.IsZero() {
		delay = maxKnownRetryPeriod
	}
	if n.Failures < 8 {
		delay = min(retryPeriod<<(n.Failures-1), delay)
	}
	n.NextProbe = now.Add(delay)
}

// expire forgets the nodes that have not answered for expiryPeriod. When the book is close to full it also
// forgets every address that failed its probe and never answered, to make room for new ones.
func (b *addressBook) expire(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	crowded := len(b.nodes) > maxAddresses*9/10
	for _, n := range b.nodes {
		if n.probing {
			continue
		}
		lastSign := n.FirstSeen
		if n.LastSuccess.After(lastSign) {
			lastSign = n.LastSuccess
		}
		if now.Sub(lastSign) > expiryPeriod || (crowded && n.LastSuccess.IsZero() && n.Failures > 0) {
			b.remove(n)
		}
	}
}

func (b *addressBook) counts(now time.Time) (known, ipv4, ipv6 int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refreshGood(now)
	return len(b.nodes), len(b.goodIPv4), len(b.goodIPv6)
}

// refreshGood lists the nodes to serve again if the list is older than goodCachePeriod.
func (b *addressBook) refreshGood(now time.Time) {
	if age := now.Sub(b.goodTime); age >= 0 && age < goodCachePeriod {
		return
	}
	b.goodTime = now
	b.goodIPv4, b.goodIPv6 = nil, nil
	for _, n := range b.nodes {
		if !n.isGood(now) || !b.isServable(n.Address) {
			continue
		}
		if ip := n.Address.Addr(); ip.Is4() {
			b.goodIPv4 = append(b.goodIPv4, ip)
		} else {
			b.goodIPv6 = append(b.goodIPv6, ip)
		}
	}
}

// good returns the nodes to serve, in random order.
func (b *addressBook) good(now time.Time, ipv4, ipv6 bool) []netip.Addr {
	b.mu.Lock()
	b.refreshGood(now)
	var ips []netip.Addr
	if ipv4 {
		ips = append(ips, b.goodIPv4...)
	}
	if ipv6 {
		ips = append(ips, b.goodIPv6...)
	}
	b.mu.Unlock()
	rand.Shuffle(len(ips), func(i, j int) { ips[i], ips[j] = ips[j], ips[i] })
	return ips
}

// pick returns up to count of ips, which are in random order, with at most maxPerGroup of one network group
// unless there are not enough groups to fill the answer.
func pick(ips []netip.Addr, count int) []netip.Addr {
	picked := make([]netip.Addr, 0, min(count, len(ips)))
	var rest []netip.Addr
	perGroup := make(map[netip.Prefix]int)
	for _, ip := range ips {
		if len(picked) == count {
			return picked
		}
		bits := 32
		if ip.Is4() {
			bits = 16
		}
		group, _ := ip.Prefix(bits)
		if perGroup[group] >= maxPerGroup {
			rest = append(rest, ip)
			continue
		}
		perGroup[group]++
		picked = append(picked, ip)
	}
	return append(picked, rest[:min(len(rest), count-len(picked))]...)
}

func (b *addressBook) load(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errors.Wrap(err, "could not read the known nodes")
	}
	var nodes []*node
	if err := json.Unmarshal(data, &nodes); err != nil {
		return errors.Wrapf(err, "could not parse the known nodes in %s", path)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	for _, n := range nodes {
		if n == nil || !n.Address.IsValid() || len(b.nodes) >= maxAddresses {
			continue
		}
		if _, ok := b.nodes[n.Address]; !ok {
			b.insert(n)
		}
	}
	return nil
}

// save replaces the file at path in one step, so that a crash cannot leave half of it.
func (b *addressBook) save(path string) error {
	b.mu.Lock()
	nodes := make([]*node, 0, len(b.nodes))
	for _, n := range b.nodes {
		nodes = append(nodes, n)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Address.Compare(nodes[j].Address) < 0 })
	data, err := json.MarshalIndent(nodes, "", " ")
	b.mu.Unlock()
	if err != nil {
		return errors.WithStack(err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return errors.WithStack(err)
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return errors.WithStack(err)
	}
	return errors.WithStack(os.Rename(temporary, path))
}
