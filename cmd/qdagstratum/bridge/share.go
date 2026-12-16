package bridge

import (
	"strconv"
	"strings"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
)

// handleSubmit checks a mining.submit: [worker, jobID, nonce] or [worker, jobID, nonce, powHash].
//
// The nonce is the full 8-byte nonce in hex. When the miner sends the PoW hash too it must be the
// one the bridge computes. A share is checked against the difficulty its job was sent with, and one
// that meets the network target is submitted as a block.
func (c *client) handleSubmit(req *request) error {
	c.lock.Lock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "share.handleSubmit.c.lock.Lock")
	subscribed, ws := c.subscribed, c.workerStats
	c.lock.Unlock()
	_lockTiming1()
	if ws == nil {
		return c.reply(req, nil, errUnauthorized)
	}
	if !subscribed {
		return c.reply(req, nil, errNotSubscribed)
	}
	if c.bridge.inIBD.Load() {
		c.bridge.stats.invalidShare(ws, invalidStale)
		return c.reply(req, nil, errStaleShare)
	}

	jobID, nonce, claimedPoWHash, ok := parseSubmit(req.Params)
	if !ok {
		c.bridge.stats.invalidShare(ws, invalidPoW)
		return c.reply(req, nil, errIncorrectData)
	}
	sj, ok := c.findJob(jobID)
	if !ok {
		c.bridge.stats.invalidShare(ws, invalidStale)
		return c.reply(req, nil, errStaleShare)
	}
	j := sj.job
	if !j.claimNonce(nonce) {
		c.bridge.stats.invalidShare(ws, invalidDuplicate)
		return c.reply(req, nil, errDuplicate)
	}

	state := *j.state
	state.Nonce = nonce
	powNum, powHash := state.CalculateProofOfWorkValue()
	if claimedPoWHash != nil && !claimedPoWHash.Equal(powHash) {
		c.bridge.stats.invalidShare(ws, invalidPoW)
		return c.reply(req, nil, errIncorrectPoW)
	}
	if powNum.Cmp(diffToTarget(sj.diff)) > 0 {
		c.bridge.stats.invalidShare(ws, invalidLowDiff)
		return c.reply(req, nil, errLowDifficulty)
	}

	c.bridge.stats.share(ws, sj.diff)
	c.lock.Lock()
	_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "share.handleSubmit.c.lock.Lock.2")
	c.vardiff.shares++
	c.lock.Unlock()
	_lockTiming2()
	if powNum.Cmp(&state.Target) <= 0 {
		c.bridge.submitBlock(c, j, nonce, powHash)
	}
	return c.reply(req, true, nil)
}

func parseSubmit(params []any) (jobID uint64, nonce uint64, powHash *externalapi.DomainHash, ok bool) {
	if len(params) < 3 {
		return 0, 0, nil, false
	}
	jobIDString, ok := params[1].(string)
	if !ok {
		return 0, 0, nil, false
	}
	jobID, err := strconv.ParseUint(jobIDString, 10, 64)
	if err != nil {
		return 0, 0, nil, false
	}
	nonceString, ok := params[2].(string)
	if !ok {
		return 0, 0, nil, false
	}
	nonceString = strings.TrimPrefix(strings.ToLower(nonceString), "0x")
	if nonceString == "" || len(nonceString) > 16 {
		return 0, 0, nil, false
	}
	nonce, err = strconv.ParseUint(nonceString, 16, 64)
	if err != nil {
		return 0, 0, nil, false
	}
	if len(params) >= 4 {
		powHashString, ok := params[3].(string)
		if !ok {
			return 0, 0, nil, false
		}
		powHash, err = externalapi.NewDomainHashFromString(strings.TrimPrefix(strings.ToLower(powHashString), "0x"))
		if err != nil {
			return 0, 0, nil, false
		}
	}
	return jobID, nonce, powHash, true
}
