package bridge

import (
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/pow"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
)

// job is one block template handed to the miners of one wallet. It is immutable except for the set
// of nonces already submitted against it.
type job struct {
	id     uint64
	wallet string
	block  *externalapi.DomainBlock
	// state holds the pre-PoW hash, the timestamp and the network target. A share is checked on a
	// copy of it, the same way qdagminer mines.
	state       *pow.State
	parentsKey  string
	networkDiff float64
	isSynced    bool

	noncesLock sync.Mutex
	nonces     map[uint64]struct{}
}

func newJob(id uint64, wallet string, block *externalapi.DomainBlock, isSynced bool) *job {
	state := pow.NewState(block.Header.ToMutable())
	return &job{
		id:          id,
		wallet:      wallet,
		block:       block,
		state:       state,
		parentsKey:  keyOfParents(block.Header.DirectParents()),
		networkDiff: targetToDiff(&state.Target),
		isSynced:    isSynced,
		nonces:      make(map[uint64]struct{}),
	}
}

// claimNonce records nonce as submitted and reports whether it was new.
func (j *job) claimNonce(nonce uint64) bool {
	j.noncesLock.Lock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "job.claimNonce.j.noncesLock.Lock")
	defer _lockTiming1()
	defer j.noncesLock.Unlock()
	if _, ok := j.nonces[nonce]; ok {
		return false
	}
	j.nonces[nonce] = struct{}{}
	return true
}

func (j *job) idString() string {
	return strconv.FormatUint(j.id, 10)
}

// notifyParams returns the mining.notify params of the job.
//
// The default form is [id, [w0, w1, w2, w3], timestamp]: the pre-PoW hash as four little-endian
// uint64 words, and the header timestamp in milliseconds. The big-job form, which BzMiner expects, is
// [id, hex], where hex is the 40 bytes PRE_POW_HASH || TIME (little-endian) that the PoW hash starts
// with. Either way the miner appends 32 zero bytes and its nonce, as pow.State.CalculateProofOfWorkValue does.
func (j *job) notifyParams(bigJob bool) []any {
	prePowHash := j.state.PrevHeader.ByteArray()
	if bigJob {
		var buf [externalapi.DomainHashSize + 8]byte
		copy(buf[:], prePowHash[:])
		binary.LittleEndian.PutUint64(buf[externalapi.DomainHashSize:], uint64(j.state.Timestamp))
		return []any{j.idString(), hex.EncodeToString(buf[:])}
	}
	words := []uint64{
		binary.LittleEndian.Uint64(prePowHash[0:]),
		binary.LittleEndian.Uint64(prePowHash[8:]),
		binary.LittleEndian.Uint64(prePowHash[16:]),
		binary.LittleEndian.Uint64(prePowHash[24:]),
	}
	return []any{j.idString(), words, j.state.Timestamp}
}

func keyOfParents(parents []*externalapi.DomainHash) string {
	var sb strings.Builder
	for _, parent := range parents {
		sb.WriteString(parent.String())
	}
	return sb.String()
}
