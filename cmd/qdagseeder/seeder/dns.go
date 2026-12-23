package seeder

import (
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/dnsseed"
	"github.com/pkg/errors"
	"golang.org/x/net/dns/dnsmessage"
)

const (
	// maxDNSAnswer is the size every DNS client takes over UDP. Answers never need more: a node only
	// wants some peers, and small answers make the server a poor amplifier.
	maxDNSAnswer = 512
	// addressTTL is how long resolvers may keep an answer, so how long a set of nodes is handed out.
	addressTTL = 30
	zoneTTL    = 3600

	tcpTimeout     = 5 * time.Second
	maxTCPClients  = 100
	maxDNSQuestion = 4096

	// queriesPerSecond is how many UDP queries one client network (an IPv4 /24 or an IPv6 /48) gets full
	// answers to. Past it answers are empty and ask for TCP, which a forged source address cannot use.
	queriesPerSecond = 20
	maxLimiterGroups = 100_000
)

// dnsServer is an authoritative server for one zone. The zone's own name, and "n." below it, which is
// what nodes ask for (see dnsseed.SeedFromDNS), have the good nodes as A and AAAA records.
type dnsServer struct {
	zone       string // lower case, with a trailing dot
	zoneName   dnsmessage.Name
	nameserver dnsmessage.Name
	hostmaster dnsmessage.Name
	book       *addressBook
	log        *logger.Logger
	spawn      func(name string, f func())
	limiter    rateLimiter

	udp net.PacketConn
	tcp net.Listener

	mu         sync.Mutex
	stopped    bool
	tcpClients map[net.Conn]struct{}
	wg         sync.WaitGroup
}

func canonicalName(name string) (string, dnsmessage.Name, error) {
	name = strings.ToLower(strings.TrimSuffix(name, ".")) + "."
	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		if label == "" || len(label) > 63 {
			return "", dnsmessage.Name{}, errors.Errorf("%q is not a host name", name)
		}
	}
	packed, err := dnsmessage.NewName(name)
	if err != nil || len(name) > 200 {
		return "", dnsmessage.Name{}, errors.Errorf("%q is too long for a host name", name)
	}
	return name, packed, nil
}

func newDNSServer(zone, nameserver string, book *addressBook, log *logger.Logger, spawn func(string, func())) (*dnsServer, error) {
	zone, zoneName, err := canonicalName(zone)
	if err != nil {
		return nil, err
	}
	nameserver, nameserverName, err := canonicalName(nameserver)
	if err != nil {
		return nil, err
	}
	if nameserver == zone || strings.HasSuffix(nameserver, "."+zone) {
		// Its own address would have to come from this zone, which only answers with nodes.
		return nil, errors.Errorf("the name server %s must not be inside the zone %s it serves", nameserver, zone)
	}
	hostmaster, err := dnsmessage.NewName("hostmaster." + zone)
	if err != nil {
		return nil, errors.WithStack(err)
	}
	return &dnsServer{
		zone: zone, zoneName: zoneName, nameserver: nameserverName, hostmaster: hostmaster,
		book: book, log: log, spawn: spawn, tcpClients: make(map[net.Conn]struct{}),
	}, nil
}

func (s *dnsServer) start(listen string) error {
	var err error
	s.udp, err = net.ListenPacket("udp", listen)
	if err != nil {
		return errors.Wrap(err, "could not listen for DNS over UDP")
	}
	// The same port, also when listen asked for any free one.
	s.tcp, err = net.Listen("tcp", s.udp.LocalAddr().String())
	if err != nil {
		return errors.Wrap(err, "could not listen for DNS over TCP")
	}
	s.wg.Add(2)
	s.spawn("dnsServer-serveUDP", func() {
		defer s.wg.Done()
		s.serveUDP()
	})
	s.spawn("dnsServer-serveTCP", func() {
		defer s.wg.Done()
		s.serveTCP()
	})
	return nil
}

func (s *dnsServer) addr() net.Addr {
	return s.udp.LocalAddr()
}

func (s *dnsServer) stop() {
	s.mu.Lock()
	s.stopped = true
	for client := range s.tcpClients {
		_ = client.Close()
	}
	s.mu.Unlock()
	if s.udp != nil {
		_ = s.udp.Close()
	}
	if s.tcp != nil {
		_ = s.tcp.Close()
	}
	s.wg.Wait()
}

func (s *dnsServer) serveUDP() {
	buffer := make([]byte, maxDNSQuestion)
	for {
		n, client, err := s.udp.ReadFrom(buffer)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			// Windows reports a client that closed its socket as an error of the next read.
			s.log.Debugf("Reading a DNS query: %s", err)
			time.Sleep(time.Millisecond)
			continue
		}
		truncate := false
		if udpAddr, ok := client.(*net.UDPAddr); ok {
			truncate = !s.limiter.allow(udpAddr.AddrPort().Addr().Unmap(), time.Now())
		}
		if answer := s.answer(buffer[:n], truncate); answer != nil {
			if _, err := s.udp.WriteTo(answer, client); err != nil {
				s.log.Debugf("Answering a DNS query from %s: %s", client, err)
			}
		}
	}
}

func (s *dnsServer) serveTCP() {
	for {
		client, err := s.tcp.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			s.log.Debugf("Accepting a DNS client: %s", err)
			time.Sleep(10 * time.Millisecond)
			continue
		}
		s.mu.Lock()
		if s.stopped || len(s.tcpClients) >= maxTCPClients {
			s.mu.Unlock()
			_ = client.Close()
			continue
		}
		s.tcpClients[client] = struct{}{}
		s.wg.Add(1)
		s.mu.Unlock()
		s.spawn("dnsServer-serveTCPClient", func() {
			defer s.wg.Done()
			s.serveTCPClient(client)
			_ = client.Close()
			s.mu.Lock()
			delete(s.tcpClients, client)
			s.mu.Unlock()
		})
	}
}

// serveTCPClient answers queries, each prefixed with its length, until the client leaves or runs out of time.
func (s *dnsServer) serveTCPClient(client net.Conn) {
	_ = client.SetDeadline(time.Now().Add(tcpTimeout))
	var length [2]byte
	for {
		if _, err := io.ReadFull(client, length[:]); err != nil {
			return
		}
		query := make([]byte, binary.BigEndian.Uint16(length[:]))
		if len(query) > maxDNSQuestion {
			return
		}
		if _, err := io.ReadFull(client, query); err != nil {
			return
		}
		answer := s.answer(query, false)
		if answer == nil {
			return
		}
		if _, err := client.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(answer))), answer...)); err != nil {
			return
		}
	}
}

// answer returns the reply to query, or nil when it should not get one. With truncate the reply holds no
// records and tells the client to ask again over TCP.
func (s *dnsServer) answer(query []byte, truncate bool) []byte {
	var parser dnsmessage.Parser
	header, err := parser.Start(query)
	if err != nil || header.Response {
		// Replying to a response could start two servers talking to each other forever.
		return nil
	}
	reply := dnsmessage.Message{Header: dnsmessage.Header{
		ID: header.ID, Response: true, OpCode: header.OpCode, RecursionDesired: header.RecursionDesired,
	}}
	if header.OpCode != 0 {
		reply.RCode = dnsmessage.RCodeNotImplemented
		return s.pack(&reply)
	}
	questions, err := parser.AllQuestions()
	if err != nil || len(questions) != 1 {
		reply.RCode = dnsmessage.RCodeFormatError
		return s.pack(&reply)
	}
	question := questions[0]
	reply.Questions = questions
	hasEDNS, ednsVersion := findEDNS(&parser)
	if hasEDNS {
		opt := dnsmessage.ResourceHeader{}
		if err := opt.SetEDNS0(maxDNSAnswer, dnsmessage.RCodeSuccess, false); err != nil {
			return nil
		}
		if ednsVersion != 0 {
			// BADVERS, whose upper bits go in the OPT record: version 0 is all there is here.
			if err := opt.SetEDNS0(maxDNSAnswer, dnsmessage.RCode(16), false); err != nil {
				return nil
			}
			reply.Additionals = []dnsmessage.Resource{{Header: opt, Body: &dnsmessage.OPTResource{}}}
			return s.pack(&reply)
		}
		reply.Additionals = []dnsmessage.Resource{{Header: opt, Body: &dnsmessage.OPTResource{}}}
	}

	// Resolvers randomize the case of names, and expect the reply to repeat it.
	name := strings.ToLower(question.Name.String())
	if name != s.zone && !strings.HasSuffix(name, "."+s.zone) ||
		question.Class != dnsmessage.ClassINET && question.Class != dnsmessage.ClassANY {
		reply.RCode = dnsmessage.RCodeRefused
		return s.pack(&reply)
	}
	reply.Authoritative = true
	if truncate {
		reply.Truncated = true
		return s.pack(&reply)
	}
	if name != s.zone && name != string(dnsseed.SubnetworkIDPrefixChar)+"."+s.zone {
		reply.RCode = dnsmessage.RCodeNameError
		reply.Authorities = []dnsmessage.Resource{s.soa(s.zoneName)}
		return s.pack(&reply)
	}

	switch question.Type {
	case dnsmessage.TypeA:
		s.addNodes(&reply, question.Name, true)
	case dnsmessage.TypeAAAA:
		s.addNodes(&reply, question.Name, false)
	case dnsmessage.TypeNS:
		if name == s.zone {
			reply.Answers = []dnsmessage.Resource{{
				Header: resourceHeader(question.Name, dnsmessage.TypeNS, zoneTTL),
				Body:   &dnsmessage.NSResource{NS: s.nameserver},
			}}
		}
	case dnsmessage.TypeSOA:
		if name == s.zone {
			reply.Answers = []dnsmessage.Resource{s.soa(question.Name)}
		}
	}
	if len(reply.Answers) == 0 {
		// The name exists but has no such record. The SOA tells resolvers how long to remember that.
		reply.Authorities = []dnsmessage.Resource{s.soa(s.zoneName)}
	}
	return s.pack(&reply)
}

func (s *dnsServer) addNodes(reply *dnsmessage.Message, name dnsmessage.Name, ipv4 bool) {
	const (
		headerSize       = 12
		questionTailSize = 4
		optSize          = 11
		// A record repeats the name as a 2-byte pointer, then has 10 bytes of type, class, TTL and length.
		recordSize = 12
	)
	addressSize := net.IPv6len
	if ipv4 {
		addressSize = net.IPv4len
	}
	// The name takes one byte more on the wire than in text.
	room := maxDNSAnswer - headerSize - (len(name.String()) + 1) - questionTailSize - optSize
	ips := pick(s.book.good(time.Now(), ipv4, !ipv4), room/(recordSize+addressSize))
	for _, ip := range ips {
		resource := dnsmessage.Resource{}
		if ipv4 {
			resource.Header = resourceHeader(name, dnsmessage.TypeA, addressTTL)
			resource.Body = &dnsmessage.AResource{A: ip.As4()}
		} else {
			resource.Header = resourceHeader(name, dnsmessage.TypeAAAA, addressTTL)
			resource.Body = &dnsmessage.AAAAResource{AAAA: ip.As16()}
		}
		reply.Answers = append(reply.Answers, resource)
	}
}

func resourceHeader(name dnsmessage.Name, recordType dnsmessage.Type, ttl uint32) dnsmessage.ResourceHeader {
	return dnsmessage.ResourceHeader{Name: name, Type: recordType, Class: dnsmessage.ClassINET, TTL: ttl}
}

func (s *dnsServer) soa(name dnsmessage.Name) dnsmessage.Resource {
	return dnsmessage.Resource{
		Header: resourceHeader(name, dnsmessage.TypeSOA, addressTTL),
		Body: &dnsmessage.SOAResource{
			NS: s.nameserver, MBox: s.hostmaster, Serial: uint32(time.Now().Unix()),
			Refresh: 3600, Retry: 600, Expire: 86400, MinTTL: addressTTL,
		},
	}
}

func (s *dnsServer) pack(reply *dnsmessage.Message) []byte {
	packed, err := reply.Pack()
	if err != nil {
		s.log.Warnf("Could not pack a DNS reply: %s", err)
		return nil
	}
	return packed
}

// findEDNS returns whether the query has an EDNS record, and its version.
func findEDNS(parser *dnsmessage.Parser) (found bool, version uint8) {
	if parser.SkipAllAnswers() != nil || parser.SkipAllAuthorities() != nil {
		return false, 0
	}
	for {
		header, err := parser.AdditionalHeader()
		if err != nil {
			return false, 0
		}
		if header.Type == dnsmessage.TypeOPT {
			return true, uint8(header.TTL >> 16)
		}
		if parser.SkipAdditional() != nil {
			return false, 0
		}
	}
}

// rateLimiter counts the queries of each client network in the current second. Only serveUDP uses it.
type rateLimiter struct {
	second int64
	counts map[netip.Prefix]int
}

func (l *rateLimiter) allow(ip netip.Addr, now time.Time) bool {
	if second := now.Unix(); second != l.second || l.counts == nil {
		l.second = second
		l.counts = make(map[netip.Prefix]int)
	}
	bits := 48
	if ip.Is4() {
		bits = 24
	}
	group, err := ip.Prefix(bits)
	if err != nil {
		return false
	}
	if _, ok := l.counts[group]; !ok && len(l.counts) >= maxLimiterGroups {
		return false
	}
	l.counts[group]++
	return l.counts[group] <= queriesPerSecond
}
