// Package seeder crawls the P2P network and serves the nodes it can reach over DNS and gRPC, in the form
// infrastructure/network/dnsseed asks for them.
package seeder

import (
	"context"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/util/panics"
	"github.com/pkg/errors"
	"google.golang.org/grpc"
)

const (
	saveInterval  = 5 * time.Minute
	statsInterval = time.Minute
	crawlInterval = time.Second
	// configuredPeerInterval is how often the configured peers are probed when nothing else is due, so
	// that a seeder started before its peers, or cut off for a long time, finds the network again.
	configuredPeerInterval = time.Minute
	lookupTimeout          = 10 * time.Second
)

// Config is a Seeder's configuration.
type Config struct {
	Params *dagconfig.Params
	// Peers are the nodes to start crawling from, as host or host:port.
	Peers []string
	// AddressFile keeps the known nodes between runs. Empty keeps them in memory only.
	AddressFile string

	// Zone is the seed's host name. Empty turns DNS off.
	Zone string
	// Nameserver is the name of this server in the zone's NS and SOA records.
	Nameserver string
	// DNSListen is the address to answer DNS on, over UDP and TCP.
	DNSListen string
	// GRPCListen is the address to answer gRPC on. Empty turns gRPC off.
	GRPCListen string

	// Workers is how many nodes are probed at the same time.
	Workers int
	// RecheckPeriod is how often a node that answers is probed again.
	RecheckPeriod time.Duration
	Log           *logger.Logger

	// serveLoopback makes loopback addresses servable, for tests.
	serveLoopback bool
}

// Seeder crawls a network and serves its nodes.
type Seeder struct {
	cfg    *Config
	log    *logger.Logger
	spawn  func(name string, f func())
	book   *addressBook
	prober *prober

	dns        *dnsServer
	grpcServer *grpc.Server
	grpcAddr   net.Addr

	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	stopOnce sync.Once
}

// New returns a Seeder that is not running yet.
func New(cfg *Config) (*Seeder, error) {
	if cfg.Workers < 1 {
		return nil, errors.New("the number of workers must be positive")
	}
	if cfg.RecheckPeriod < time.Second || cfg.RecheckPeriod >= goodPeriod {
		return nil, errors.Errorf("the recheck period must be at least 1s and shorter than %s", goodPeriod)
	}
	defaultPort, err := strconv.ParseUint(cfg.Params.DefaultPort, 10, 16)
	if err != nil {
		return nil, errors.Wrap(err, "the network's default port")
	}

	book := newAddressBook(uint16(defaultPort), cfg.RecheckPeriod, cfg.Params.AcceptUnroutable, cfg.serveLoopback)
	if cfg.AddressFile != "" {
		if err := book.load(cfg.AddressFile); err != nil {
			return nil, err
		}
	}
	if len(cfg.Peers) == 0 && book.size() == 0 {
		return nil, errors.New("no known nodes to crawl from: give at least one with --addpeer")
	}

	s := &Seeder{cfg: cfg, log: cfg.Log, spawn: panics.GoroutineWrapperFunc(cfg.Log), book: book}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	if cfg.Zone != "" {
		s.dns, err = newDNSServer(cfg.Zone, cfg.Nameserver, book, s.log, s.spawn)
		if err != nil {
			return nil, err
		}
	}
	s.prober, err = newProber(cfg.Params)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Start begins serving and crawling. After an error the Seeder still has to be stopped.
func (s *Seeder) Start() error {
	if s.dns != nil {
		if err := s.dns.start(s.cfg.DNSListen); err != nil {
			return err
		}
		s.log.Infof("Answering DNS for %s on %s", s.cfg.Zone, s.dns.addr())
	}
	if s.cfg.GRPCListen != "" {
		if err := s.startGRPC(s.cfg.GRPCListen); err != nil {
			return err
		}
		s.log.Infof("Answering gRPC on %s", s.grpcAddr)
	}

	s.log.Infof("Crawling %s from %d known nodes", s.cfg.Params.Name, s.book.size())
	s.run("crawl", s.crawl)
	s.run("maintain", s.maintain)
	return nil
}

func (s *Seeder) run(name string, f func()) {
	s.wg.Add(1)
	s.spawn("Seeder-"+name, func() {
		defer s.wg.Done()
		f()
	})
}

// Stop ends serving and crawling, and saves the known nodes.
func (s *Seeder) Stop() {
	s.stopOnce.Do(func() {
		s.cancel()
		if s.dns != nil {
			s.dns.stop()
		}
		if s.grpcServer != nil {
			s.grpcServer.Stop()
		}
		s.prober.stop()
		s.wg.Wait()
		s.save()
	})
}

func (s *Seeder) save() {
	if s.cfg.AddressFile == "" {
		return
	}
	if err := s.book.save(s.cfg.AddressFile); err != nil {
		s.log.Errorf("Could not save the known nodes: %s", err)
	}
}

// crawl hands the addresses that are due to the workers until the Seeder stops.
func (s *Seeder) crawl() {
	jobs := make(chan address)
	var workers sync.WaitGroup
	for range s.cfg.Workers {
		workers.Add(1)
		s.spawn("Seeder-worker", func() {
			defer workers.Done()
			for addr := range jobs {
				s.probe(addr)
			}
		})
	}
	defer workers.Wait()
	defer close(jobs)

	ticker := time.NewTicker(crawlInterval)
	defer ticker.Stop()
	var configuredPeersAdded time.Time
	for {
		if time.Since(configuredPeersAdded) >= configuredPeerInterval {
			s.addConfiguredPeers()
			configuredPeersAdded = time.Now()
		}
		for _, addr := range s.book.takeDue(time.Now(), 4*s.cfg.Workers) {
			select {
			case jobs <- addr:
			case <-s.ctx.Done():
				return
			}
		}
		select {
		case <-ticker.C:
		case <-s.ctx.Done():
			return
		}
	}
}

func (s *Seeder) addConfiguredPeers() {
	for _, peer := range s.cfg.Peers {
		host, port, err := net.SplitHostPort(peer)
		if err != nil {
			host, port = peer, s.cfg.Params.DefaultPort
		}
		portNumber, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			s.log.Errorf("Peer %s has an invalid port", peer)
			continue
		}
		ctx, cancel := context.WithTimeout(s.ctx, lookupTimeout)
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		cancel()
		if err != nil {
			s.log.Warnf("Could not look up peer %s: %s", peer, err)
			continue
		}
		for _, ip := range ips {
			s.book.addConfigured(newAddress(ip, uint16(portNumber)), time.Now())
		}
	}
}

func (s *Seeder) probe(addr address) {
	result, err := s.prober.probe(s.ctx, addr)
	if s.ctx.Err() != nil {
		// The probe was cut off by Stop, which says nothing about the node.
		return
	}
	if err != nil {
		s.log.Debugf("%s did not answer: %s", addr, err)
		s.book.markFailure(addr, time.Now())
		return
	}
	s.book.markSuccess(addr, result.userAgent, time.Now())
	added := s.book.add(result.addresses, time.Now())
	s.log.Debugf("%s (%q) answered with %d addresses, %d of them new", addr, result.userAgent, len(result.addresses), added)
}

// maintain expires, saves and counts the known nodes.
func (s *Seeder) maintain() {
	saveTicker := time.NewTicker(saveInterval)
	defer saveTicker.Stop()
	statsTicker := time.NewTicker(statsInterval)
	defer statsTicker.Stop()
	for {
		select {
		case <-saveTicker.C:
			s.book.expire(time.Now())
			s.save()
		case <-statsTicker.C:
			known, ipv4, ipv6 := s.book.counts(time.Now())
			s.log.Infof("%d nodes known, serving %d over IPv4 and %d over IPv6", known, ipv4, ipv6)
		case <-s.ctx.Done():
			return
		}
	}
}
