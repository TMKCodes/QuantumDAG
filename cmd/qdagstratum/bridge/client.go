package bridge

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/QuantumDAG/QDAG/v2/util"
	"github.com/pkg/errors"
)

const (
	// handshakeTimeout is how long a new connection has to authorize.
	handshakeTimeout = 30 * time.Second
	// idleTimeout disconnects an authorized miner that sent nothing for this long. Vardiff lowers the
	// difficulty of a quiet miner well before that.
	idleTimeout  = 15 * time.Minute
	writeTimeout = 5 * time.Second
	// maxLineLength bounds one request; real ones are a few hundred bytes.
	maxLineLength = 16 * 1024
	// maxAuthorizations bounds the authorizations of one connection. A proxy may authorize a few rigs
	// on one connection; the latest one is the one mining.
	maxAuthorizations   = 4
	maxWorkerNameLength = 64
	maxRemoteAppLength  = 128
)

type sentJob struct {
	job  *job
	diff float64
}

// client is one miner connection.
type client struct {
	bridge     *Bridge
	conn       net.Conn
	remoteIP   string
	extranonce string
	closed     atomic.Bool

	writeLock sync.Mutex
	// jobLock keeps a set_difficulty and the notify it applies to together on the wire.
	jobLock sync.Mutex

	lock           sync.Mutex
	subscribed     bool
	remoteApp      string
	bigJob         bool
	authorizations int
	wallet         string
	worker         string
	workerStats    *workerStats
	diff           float64
	sentDiff       float64
	jobs           [jobHistory]sentJob
	nextJob        int
	vardiff        vardiffState
}

func newClient(b *Bridge, conn net.Conn, extranonce string) *client {
	remoteIP := conn.RemoteAddr().String()
	if host, _, err := net.SplitHostPort(remoteIP); err == nil {
		remoteIP = host
	}
	return &client{
		bridge:     b,
		conn:       conn,
		remoteIP:   remoteIP,
		extranonce: extranonce,
		diff:       b.cfg.StartDiff,
	}
}

func (c *client) String() string {
	c.lock.Lock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "client.String.c.lock.Lock")
	defer _lockTiming1()
	defer c.lock.Unlock()
	return c.nameLocked()
}

func (c *client) nameLocked() string {
	if c.wallet == "" {
		return c.remoteIP
	}
	return fmt.Sprintf("%s.%s@%s", c.wallet, c.worker, c.remoteIP)
}

func (c *client) run() {
	defer c.close()
	c.bridge.log.Debugf("Miner connected from %s", c.conn.RemoteAddr())
	scanner := bufio.NewScanner(c.conn)
	scanner.Buffer(make([]byte, 0, 1024), maxLineLength)
	for {
		c.lock.Lock()
		_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "client.run.c.lock.Lock")
		timeout := handshakeTimeout
		if c.wallet != "" {
			timeout = idleTimeout
		}
		c.lock.Unlock()
		_lockTiming2()
		_ = c.conn.SetReadDeadline(time.Now().Add(timeout))
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil && !c.closed.Load() {
				c.bridge.log.Debugf("Disconnecting %s: %s", c, err)
			}
			return
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			c.bridge.log.Debugf("Disconnecting %s: malformed request: %s", c, err)
			return
		}
		if err := c.handle(&req); err != nil {
			c.bridge.log.Infof("Disconnecting %s: %s", c, err)
			return
		}
	}
}

// close closes the connection and unregisters the miner. It is safe to call more than once.
func (c *client) close() {
	if c.closed.Swap(true) {
		return
	}
	_ = c.conn.Close()
	c.lock.Lock()
	_lockTiming3 := logger.LogAndMeasureExecutionTime(log, "client.close.c.lock.Lock")
	wallet, ws := c.wallet, c.workerStats
	name := c.nameLocked()
	c.lock.Unlock()
	_lockTiming3()
	c.bridge.disconnected(c, wallet)
	c.bridge.stats.connections.Dec()
	if ws != nil {
		c.bridge.stats.release(ws)
	}
	c.bridge.log.Debugf("Miner %s disconnected", name)
}

// handle answers one request. An error disconnects the miner.
func (c *client) handle(req *request) error {
	switch req.Method {
	case methodSubscribe:
		return c.handleSubscribe(req)
	case methodExtranonceSubscribe:
		return c.reply(req, true, nil)
	case methodAuthorize:
		return c.handleAuthorize(req)
	case methodSubmit:
		return c.handleSubmit(req)
	default:
		c.bridge.log.Debugf("Unknown method %q from %s", req.Method, c)
		if req.ID == nil {
			return nil
		}
		return c.reply(req, nil, errUnknownMethod)
	}
}

func (c *client) handleSubscribe(req *request) error {
	remoteApp := ""
	if len(req.Params) > 0 {
		if app, ok := req.Params[0].(string); ok {
			remoteApp = truncate(printable(app), maxRemoteAppLength)
		}
	}
	c.lock.Lock()
	_lockTiming4 := logger.LogAndMeasureExecutionTime(log, "client.handleSubscribe.c.lock.Lock")
	c.subscribed = true
	c.remoteApp = remoteApp
	c.bigJob = c.bridge.cfg.BigJobRegex.MatchString(remoteApp)
	c.lock.Unlock()
	_lockTiming4()
	c.bridge.log.Debugf("Miner %s subscribed with %q", c, remoteApp)
	return c.reply(req, []any{true, "EthereumStratum/1.0.0"}, nil)
}

func (c *client) handleAuthorize(req *request) error {
	if len(req.Params) < 1 {
		return c.reply(req, nil, errIncorrectData)
	}
	login, ok := req.Params[0].(string)
	if !ok {
		return c.reply(req, nil, errIncorrectData)
	}
	address, worker, err := parseLogin(login, c.bridge.cfg.Prefix)
	if err != nil {
		c.bridge.log.Infof("Miner %s sent an invalid login %q: %s", c, truncate(printable(login), 128), err)
		if replyErr := c.reply(req, false, []any{24, err.Error(), nil}); replyErr != nil {
			return replyErr
		}
		return errors.New("invalid login")
	}

	c.lock.Lock()
	_lockTiming5 := logger.LogAndMeasureExecutionTime(log, "client.handleAuthorize.c.lock.Lock")
	c.authorizations++
	if c.authorizations > maxAuthorizations {
		c.lock.Unlock()
		_lockTiming5()
		return errors.Errorf("more than %d authorizations on one connection", maxAuthorizations)
	}
	previousWallet, previousStats := c.wallet, c.workerStats
	c.wallet, c.worker = address, worker
	c.workerStats = c.bridge.stats.acquire(address, worker)
	if previousWallet != address {
		// Jobs of another wallet pay someone else; shares for them no longer count for this login.
		c.jobs = [jobHistory]sentJob{}
	}
	c.vardiff.reset(time.Now())
	c.lock.Unlock()
	_lockTiming5()
	if previousStats != nil {
		c.bridge.stats.release(previousStats)
	}

	current := c.bridge.authorized(c, previousWallet, address)
	if err := c.reply(req, true, nil); err != nil {
		return err
	}
	if c.extranonce != "" {
		if err := c.send(notification{Version: jsonRPCVersion, Method: methodSetExtranonce, Params: []any{c.extranonce}}); err != nil {
			return err
		}
	}
	c.bridge.log.Infof("Miner %s authorized", c)
	if current != nil && (current.isSynced || c.bridge.cfg.MineWhenNotSynced) {
		c.sendJob(current)
	} else {
		c.bridge.NotifyNewTemplate()
	}
	return nil
}

// sendJob sends j to the miner, preceded by its share difficulty when that changed.
func (c *client) sendJob(j *job) {
	c.jobLock.Lock()
	_lockTiming6 := logger.LogAndMeasureExecutionTime(log, "client.sendJob.c.jobLock.Lock")
	defer _lockTiming6()
	defer c.jobLock.Unlock()

	c.lock.Lock()
	_lockTiming7 := logger.LogAndMeasureExecutionTime(log, "client.sendJob.c.lock.Lock")
	if c.bridge.inIBD.Load() || c.wallet != j.wallet || c.closed.Load() {
		c.lock.Unlock()
		_lockTiming7()
		return
	}
	diff := c.diff
	if c.bridge.cfg.Solo || diff > j.networkDiff {
		// A share harder than a block would hide blocks from the bridge.
		diff = j.networkDiff
	}
	sendDiff := diff != c.sentDiff
	c.sentDiff = diff
	c.jobs[c.nextJob] = sentJob{job: j, diff: diff}
	c.nextJob = (c.nextJob + 1) % jobHistory
	bigJob, ws := c.bigJob, c.workerStats
	c.lock.Unlock()
	_lockTiming7()

	if sendDiff {
		if err := c.send(notification{Version: jsonRPCVersion, Method: methodSetDifficulty, Params: []any{diff}}); err != nil {
			return
		}
	}
	if err := c.send(notification{ID: j.idString(), Version: jsonRPCVersion, Method: methodNotify, Params: j.notifyParams(bigJob)}); err != nil {
		return
	}
	c.bridge.stats.job(ws)
}

// findJob returns the job with the given ID among those recently sent to the miner.
func (c *client) findJob(id uint64) (sentJob, bool) {
	c.lock.Lock()
	_lockTiming8 := logger.LogAndMeasureExecutionTime(log, "client.findJob.c.lock.Lock")
	defer _lockTiming8()
	defer c.lock.Unlock()
	for _, sj := range c.jobs {
		if sj.job != nil && sj.job.id == id {
			return sj, true
		}
	}
	return sentJob{}, false
}

func (c *client) clearJobs() {
	c.lock.Lock()
	_lockTiming9 := logger.LogAndMeasureExecutionTime(log, "client.clearJobs.c.lock.Lock")
	defer _lockTiming9()
	defer c.lock.Unlock()
	c.jobs = [jobHistory]sentJob{}
}

func (c *client) updateVardiff(now time.Time) {
	c.lock.Lock()
	_lockTiming10 := logger.LogAndMeasureExecutionTime(log, "client.updateVardiff.c.lock.Lock")
	defer _lockTiming10()
	defer c.lock.Unlock()
	if c.wallet == "" {
		return
	}
	newDiff, changed := c.vardiff.next(c.diff, c.bridge.cfg.SharesPerMinute, now)
	if changed {
		c.bridge.log.Debugf("Vardiff: %s from %g to %g", c.nameLocked(), c.diff, newDiff)
		// It takes effect with the next job, which comes with the new set_difficulty.
		c.diff = newDiff
	}
}

// stats runs f on the miner's worker stats, if it authorized.
func (c *client) stats(f func(ws *workerStats)) {
	c.lock.Lock()
	_lockTiming11 := logger.LogAndMeasureExecutionTime(log, "client.stats.c.lock.Lock")
	ws := c.workerStats
	c.lock.Unlock()
	_lockTiming11()
	if ws != nil {
		f(ws)
	}
}

func (c *client) reply(req *request, result any, rpcErr []any) error {
	return c.send(response{ID: req.ID, Result: result, Error: rpcErr})
}

// send writes one message. A failed write closes the connection.
func (c *client) send(message any) error {
	encoded, err := json.Marshal(message)
	if err != nil {
		return errors.Wrap(err, "error encoding a stratum message")
	}
	encoded = append(encoded, '\n')
	c.writeLock.Lock()
	_lockTiming12 := logger.LogAndMeasureExecutionTime(log, "client.send.c.writeLock.Lock")
	defer _lockTiming12()
	defer c.writeLock.Unlock()
	if c.closed.Load() {
		return errors.New("connection closed")
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := c.conn.Write(encoded); err != nil {
		// No caller holds the client's or the bridge's lock while sending, so closing here is safe.
		c.close()
		return errors.Wrap(err, "error writing to the miner")
	}
	return nil
}

// parseLogin splits a mining.authorize login, "address.worker", and checks the address. The network
// prefix may be left out.
func parseLogin(login string, prefix util.Bech32Prefix) (address, worker string, err error) {
	login = strings.TrimSpace(login)
	address, worker, _ = strings.Cut(login, ".")
	if !strings.Contains(address, ":") {
		address = prefix.String() + ":" + address
	}
	decoded, err := util.DecodeAddress(strings.ToLower(address), prefix)
	if err != nil {
		return "", "", errors.Errorf("not a %s address", prefix)
	}
	return decoded.String(), truncate(printable(worker), maxWorkerNameLength), nil
}

// printable keeps the printable ASCII of s, so a name is safe in logs and as a metric label.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e {
			return -1
		}
		return r
	}, s)
}

func formatExtranonce(value uint64, size int) string {
	return fmt.Sprintf("%0*x", size*2, value)
}
