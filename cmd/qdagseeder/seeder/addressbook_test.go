package seeder

import (
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const testRecheckPeriod = 10 * time.Minute

func newTestBook() *addressBook {
	return newAddressBook(44411, testRecheckPeriod, false, false)
}

func addGood(book *addressBook, addr string, now time.Time) {
	parsed := netip.MustParseAddrPort(addr)
	book.add([]address{parsed}, now)
	book.markSuccess(parsed, "/test/", now)
}

func TestAddressBookServes(t *testing.T) {
	now := time.Now()
	book := newTestBook()
	good := netip.MustParseAddrPort("8.8.8.8:44411")
	addGood(book, good.String(), now)
	addGood(book, "8.8.4.4:5000", now) // answers, but on a port that nobody would dial
	book.add([]address{netip.MustParseAddrPort("1.1.1.1:44411")}, now)
	private := netip.MustParseAddrPort("192.168.1.1:44411")
	if book.add([]address{private, netip.MustParseAddrPort("8.8.8.9:0"), {}}, now) != 0 {
		t.Errorf("an unusable address was added")
	}
	book.addConfigured(private, now)
	book.markSuccess(private, "/test/", now)

	serves := func(at time.Time) bool {
		return slices.Equal(book.good(at, true, true), []netip.Addr{good.Addr()})
	}
	if !serves(now) {
		t.Errorf("serving %v", book.good(now, true, true))
	}
	if len(book.good(now, false, true)) != 0 {
		t.Errorf("an IPv4 node was served over IPv6")
	}
	book.markFailure(good, now)
	if !serves(now.Add(2 * goodCachePeriod)) {
		t.Errorf("a node was dropped after one missed probe")
	}
	book.markFailure(good, now)
	if serves(now.Add(4 * goodCachePeriod)) {
		t.Errorf("a node is still served after two missed probes")
	}
	book.markSuccess(good, "/test/", now)
	if !serves(now.Add(6 * goodCachePeriod)) {
		t.Errorf("a node that answers again is not served")
	}
	if serves(now.Add(goodPeriod)) {
		t.Errorf("a node is served %s after its last answer", goodPeriod)
	}
}

func TestAddressBookSchedule(t *testing.T) {
	now := time.Now()
	book := newTestBook()
	known, claimed := netip.MustParseAddrPort("8.8.8.8:44411"), netip.MustParseAddrPort("1.1.1.1:44411")
	book.add([]address{claimed, known}, now)

	if due := book.takeDue(now, 10); len(due) != 2 {
		t.Fatalf("%v is due", due)
	}
	book.addConfigured(known, now)
	if due := book.takeDue(now.Add(24*time.Hour), 10); len(due) != 0 {
		t.Fatalf("%v was handed out while being probed", due)
	}
	book.markSuccess(known, "", now)
	book.markFailure(claimed, now)
	if due := book.takeDue(now.Add(retryPeriod-1), 10); len(due) != 0 {
		t.Errorf("%v is due early", due)
	}
	// The claimed address has been due for longer, but a node that has answered goes first.
	if due := book.takeDue(now.Add(testRecheckPeriod), 1); !slices.Equal(due, []address{known}) {
		t.Errorf("%v is due first", due)
	}

	for range 100 {
		book.markFailure(known, now)
		book.markFailure(claimed, now)
	}
	if got := book.nodes[known].NextProbe.Sub(now); got != maxKnownRetryPeriod {
		t.Errorf("a node that has answered is retried after %s", got)
	}
	if got := book.nodes[claimed].NextProbe.Sub(now); got != maxRetryPeriod {
		t.Errorf("a node that never answered is retried after %s", got)
	}
	book.addConfigured(claimed, now)
	if due := book.takeDue(now, 10); !slices.Equal(due, []address{claimed}) {
		t.Errorf("a configured peer that is failing is not due: %v", due)
	}
	book.markFailure(claimed, now)

	book.expire(now.Add(expiryPeriod + time.Second))
	if book.size() != 0 || len(book.portsPerIP) != 0 {
		t.Errorf("%d nodes and %d IPs are left", book.size(), len(book.portsPerIP))
	}
}

func TestAddressBookBounds(t *testing.T) {
	now := time.Now()
	book := newTestBook()
	for port := range 100 {
		book.add([]address{netip.AddrPortFrom(netip.MustParseAddr("8.8.8.8"), uint16(1000+port))}, now)
	}
	if book.size() != maxPortsPerIP {
		t.Errorf("one IP has %d addresses", book.size())
	}
	if book.add([]address{netip.MustParseAddrPort("8.8.8.8:44411")}, now) != 1 {
		t.Errorf("made-up ports kept out the default one")
	}

	flood := make([]address, 0, maxAddresses+100)
	for i := range cap(flood) {
		flood = append(flood, netip.AddrPortFrom(netip.AddrFrom4([4]byte{20, byte(i >> 16), byte(i >> 8), byte(i)}), 44411))
	}
	book.add(flood, now)
	if book.size() != maxAddresses {
		t.Errorf("the book holds %d addresses", book.size())
	}
	for _, addr := range flood[:1000] {
		book.markFailure(addr, now)
	}
	book.expire(now)
	if book.size() != maxAddresses-1000 {
		t.Errorf("a full book kept addresses that failed: %d", book.size())
	}
}

func TestPickSpreadsNetworks(t *testing.T) {
	var ips []netip.Addr
	for i := range 50 {
		ips = append(ips, netip.MustParseAddr(fmt.Sprintf("20.1.0.%d", i)))
	}
	for i := range 10 {
		ips = append(ips, netip.MustParseAddr(fmt.Sprintf("30.%d.0.1", i)))
	}
	fromFirst := 0
	for _, ip := range pick(ips, 12) {
		if ip.As4()[0] == 20 {
			fromFirst++
		}
	}
	if fromFirst != maxPerGroup {
		t.Errorf("one network has %d of 12 answers", fromFirst)
	}
	if got := len(pick(ips, 30)); got != 30 {
		t.Errorf("picked %d of 30 although there are 60", got)
	}
	if got := len(pick(ips, 100)); got != 60 {
		t.Errorf("picked %d of 60", got)
	}
}

func TestAddressBookFile(t *testing.T) {
	now := time.Now()
	path := filepath.Join(t.TempDir(), "network", "peers.json")
	book := newTestBook()
	if err := book.load(path); err != nil {
		t.Fatalf("a missing file is an error: %+v", err)
	}
	addGood(book, "8.8.8.8:44411", now)
	addGood(book, "[2a00:1450::1]:44411", now)
	for range 2 { // The second replaces the first.
		if err := book.save(path); err != nil {
			t.Fatalf("save: %+v", err)
		}
	}
	loaded := newTestBook()
	if err := loaded.load(path); err != nil {
		t.Fatalf("load: %+v", err)
	}
	if known, ipv4, ipv6 := loaded.counts(now); known != 2 || ipv4 != 1 || ipv6 != 1 {
		t.Errorf("loaded %d nodes, serving %d and %d", known, ipv4, ipv6)
	}
}
