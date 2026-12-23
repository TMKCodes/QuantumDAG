package seeder

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/util/panics"
	"golang.org/x/net/dns/dnsmessage"
)

var testLog = logger.RegisterSubSystem("TEST")

func newTestDNSServer(t *testing.T, book *addressBook) *dnsServer {
	server, err := newDNSServer("Seed.Example.com", "ns.example.com", book, testLog, panics.GoroutineWrapperFunc(testLog))
	if err != nil {
		t.Fatalf("newDNSServer: %+v", err)
	}
	return server
}

func dnsQuery(t *testing.T, change func(*dnsmessage.Message)) []byte {
	query := dnsmessage.Message{
		Header: dnsmessage.Header{ID: 77, RecursionDesired: true},
		Questions: []dnsmessage.Question{{
			Name: dnsmessage.MustNewName("n.seed.example.com."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET,
		}},
	}
	change(&query)
	packed, err := query.Pack()
	if err != nil {
		t.Fatalf("Pack: %+v", err)
	}
	return packed
}

func edns(version uint32) []dnsmessage.Resource {
	return []dnsmessage.Resource{{
		Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName("."), Type: dnsmessage.TypeOPT, Class: 4096, TTL: version << 16},
		Body:   &dnsmessage.OPTResource{},
	}}
}

func TestDNSAnswers(t *testing.T) {
	book := newTestBook()
	now := time.Now()
	for i := range 60 {
		addGood(book, fmt.Sprintf("%d.8.8.8:44411", 11+i), now)
		addGood(book, fmt.Sprintf("[2a%02x:4f8::1]:44411", i), now)
	}
	server := newTestDNSServer(t, book)

	ask := func(name string, recordType dnsmessage.Type) func(*dnsmessage.Message) {
		return func(query *dnsmessage.Message) {
			query.Questions[0].Name = dnsmessage.MustNewName(name)
			query.Questions[0].Type = recordType
		}
	}
	longestName := "n." + strings.ToUpper("seed.example.com.")
	for name, test := range map[string]struct {
		change      func(*dnsmessage.Message)
		rcode       dnsmessage.RCode
		answers     int
		authorities int
	}{
		// (512 - 12 - 20 - 4 - 11) / (12 + 4)
		"A":              {change: ask("n.seed.example.com.", dnsmessage.TypeA), answers: 29},
		"A of the zone":  {change: ask("seed.example.com.", dnsmessage.TypeA), answers: 29},
		"other case":     {change: ask(longestName, dnsmessage.TypeA), answers: 29},
		"AAAA":           {change: ask("n.seed.example.com.", dnsmessage.TypeAAAA), answers: 16},
		"NS":             {change: ask("seed.example.com.", dnsmessage.TypeNS), answers: 1},
		"SOA":            {change: ask("seed.example.com.", dnsmessage.TypeSOA), answers: 1},
		"no such record": {change: ask("n.seed.example.com.", dnsmessage.TypeMX), authorities: 1},
		"NS below the zone": {
			change: ask("n.seed.example.com.", dnsmessage.TypeNS), authorities: 1,
		},
		"no such name": {
			change: ask("x.seed.example.com.", dnsmessage.TypeA), rcode: dnsmessage.RCodeNameError, authorities: 1,
		},
		"other zone":      {change: ask("example.com.", dnsmessage.TypeA), rcode: dnsmessage.RCodeRefused},
		"same suffix":     {change: ask("badseed.example.com.", dnsmessage.TypeA), rcode: dnsmessage.RCodeRefused},
		"other operation": {change: func(q *dnsmessage.Message) { q.OpCode = 5 }, rcode: dnsmessage.RCodeNotImplemented},
		"no question":     {change: func(q *dnsmessage.Message) { q.Questions = nil }, rcode: dnsmessage.RCodeFormatError},
	} {
		for _, withEDNS := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, EDNS %t", name, withEDNS), func(t *testing.T) {
				query := dnsQuery(t, func(query *dnsmessage.Message) {
					test.change(query)
					if withEDNS {
						query.Additionals = edns(0)
					}
				})
				packed := server.answer(query, false)
				if len(packed) > maxDNSAnswer {
					t.Errorf("the reply has %d bytes", len(packed))
				}
				var asked, reply dnsmessage.Message
				if err := asked.Unpack(query); err != nil {
					t.Fatalf("Unpack: %+v", err)
				}
				if err := reply.Unpack(packed); err != nil {
					t.Fatalf("Unpack: %+v", err)
				}
				if reply.ID != 77 || !reply.Response || reply.RecursionAvailable || !reply.RecursionDesired {
					t.Errorf("wrong header %+v", reply.Header)
				}
				if reply.RCode != test.rcode || len(reply.Answers) != test.answers || len(reply.Authorities) != test.authorities {
					t.Errorf("got %s with %d answers and %d authorities, want %s with %d and %d", reply.RCode,
						len(reply.Answers), len(reply.Authorities), test.rcode, test.answers, test.authorities)
				}
				if len(asked.Questions) > 0 && len(reply.Questions) > 0 && reply.Questions[0] != asked.Questions[0] {
					t.Errorf("the reply is to %s", reply.Questions[0].Name)
				}
				seen := make(map[string]bool)
				for _, answer := range reply.Answers {
					if answer.Header.Name != asked.Questions[0].Name || answer.Header.Type != asked.Questions[0].Type {
						t.Errorf("wrong record %+v", answer.Header)
					}
					seen[answer.Body.GoString()] = true
				}
				if len(seen) != len(reply.Answers) {
					t.Errorf("the reply repeats records")
				}
			})
		}
	}
}

func TestDNSProtocolEdges(t *testing.T) {
	server := newTestDNSServer(t, newTestBook())
	if reply := server.answer(dnsQuery(t, func(q *dnsmessage.Message) { q.Response = true }), false); reply != nil {
		t.Errorf("replied to a response")
	}
	valid := dnsQuery(t, func(q *dnsmessage.Message) { q.Additionals = edns(0) })
	for length := range valid {
		// Only that it does not panic: some of these are still valid headers.
		server.answer(valid[:length], false)
	}

	var reply dnsmessage.Message
	if err := reply.Unpack(server.answer(valid, true)); err != nil {
		t.Fatalf("Unpack: %+v", err)
	}
	if !reply.Truncated || len(reply.Answers) != 0 {
		t.Errorf("a rate-limited client got %+v", reply)
	}

	badVersion := dnsQuery(t, func(q *dnsmessage.Message) { q.Additionals = edns(1) })
	reply = dnsmessage.Message{}
	if err := reply.Unpack(server.answer(badVersion, false)); err != nil {
		t.Fatalf("Unpack: %+v", err)
	}
	if len(reply.Additionals) != 1 || reply.Additionals[0].Header.TTL>>24 != 1 || reply.RCode != 0 {
		t.Errorf("EDNS version 1 did not get BADVERS: %+v", reply)
	}

	for _, nameserver := range []string{"", "a..b", "seed.example.com", "ns.SEED.example.com."} {
		if _, err := newDNSServer("seed.example.com", nameserver, newTestBook(), testLog, nil); err == nil {
			t.Errorf("name server %q was accepted", nameserver)
		}
	}
}

func TestRateLimiter(t *testing.T) {
	var limiter rateLimiter
	now := time.Unix(1000, 0)
	allowed := 0
	for i := range 100 {
		if limiter.allow(netip.AddrFrom4([4]byte{8, 8, 8, byte(i)}), now) {
			allowed++
		}
	}
	if allowed != queriesPerSecond {
		t.Errorf("one network got %d answers in a second", allowed)
	}
	if !limiter.allow(netip.MustParseAddr("8.8.9.1"), now) {
		t.Errorf("another network was limited")
	}
	if !limiter.allow(netip.MustParseAddr("8.8.8.1"), now.Add(time.Second)) {
		t.Errorf("the limit outlived its second")
	}
}
