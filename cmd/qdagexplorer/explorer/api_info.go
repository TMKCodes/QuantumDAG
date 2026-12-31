package explorer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/coinbasemanager"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/mempool"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
	"github.com/QuantumDAG/QDAG/v2/version"
	"github.com/pkg/errors"
)

const maxIndexAge = 10 * time.Minute

func coins(sompi uint64) float64 { return float64(sompi) / constants.SompiPerQuantumDAG }

// hashesPerSecond is what it takes to find blocks of this difficulty at the network's rate.
func (e *Explorer) hashesPerSecond(difficulty float64) float64 {
	return difficulty * 2 * e.blocksPerSecond()
}

func (e *Explorer) dagInfo(ctx context.Context) (*appmessage.GetBlockDAGInfoResponseMessage, error) {
	return nodeCall(ctx, e.node, func(client *rpcclient.RPCClient) (*appmessage.GetBlockDAGInfoResponseMessage, error) {
		return client.GetBlockDAGInfo()
	})
}

func (e *Explorer) nodeInfo(ctx context.Context) (*appmessage.GetInfoResponseMessage, error) {
	return nodeCall(ctx, e.node, func(client *rpcclient.RPCClient) (*appmessage.GetInfoResponseMessage, error) {
		return client.GetInfo()
	})
}

type dagInfoJSON struct {
	NetworkName         string   `json:"networkName"`
	BlockCount          string   `json:"blockCount"`
	HeaderCount         string   `json:"headerCount"`
	TipHashes           []string `json:"tipHashes"`
	Difficulty          float64  `json:"difficulty"`
	PastMedianTime      string   `json:"pastMedianTime"`
	VirtualParentHashes []string `json:"virtualParentHashes"`
	PruningPointHash    string   `json:"pruningPointHash"`
	VirtualDAAScore     string   `json:"virtualDaaScore"`
	BlueScore           string   `json:"blueScore"`
}

func (e *Explorer) renderDAGInfo(ctx context.Context) (*dagInfoJSON, error) {
	info, err := e.dagInfo(ctx)
	if err != nil {
		return nil, err
	}
	return &dagInfoJSON{
		NetworkName: info.NetworkName, BlockCount: strconv.FormatUint(info.BlockCount, 10),
		HeaderCount: strconv.FormatUint(info.HeaderCount, 10), TipHashes: info.TipHashes, Difficulty: info.Difficulty,
		PastMedianTime:      strconv.FormatInt(info.PastMedianTime, 10),
		VirtualParentHashes: info.VirtualParentHashes, PruningPointHash: info.PruningPointHash,
		VirtualDAAScore: strconv.FormatUint(info.VirtualDAAScore, 10), BlueScore: strconv.FormatUint(info.BlueScore, 10),
	}, nil
}

func (e *Explorer) getBlockDAG(c *call) (*answer, error) {
	info, err := e.renderDAGInfo(c.Context())
	return &answer{value: info, fromNode: true}, err
}

// currentState is the index's state for an endpoint that cannot answer without one.
func currentState(view *View) (*State, error) {
	state, err := view.State()
	if err != nil {
		return nil, err
	}
	if state == nil || state.Importing {
		return nil, &apiError{status: http.StatusServiceUnavailable, message: "The index is being made. Try again in a few minutes."}
	}
	return state, nil
}

type coinSupplyJSON struct {
	CirculatingSupply string `json:"circulatingSupply"`
	TotalSupply       string `json:"totalSupply"`
	MaxSupply         string `json:"maxSupply"`
}

func (e *Explorer) renderCoinSupply(view *View) (*coinSupplyJSON, error) {
	state, err := currentState(view)
	if err != nil {
		return nil, err
	}
	supply := strconv.FormatUint(state.Supply, 10)
	return &coinSupplyJSON{
		CirculatingSupply: supply, TotalSupply: supply,
		MaxSupply: strconv.FormatUint(maxSupply(e.params, e.blocksPerYear()), 10),
	}, nil
}

func (e *Explorer) getCoinSupply(c *call) (*answer, error) {
	supply, err := e.renderCoinSupply(c.view)
	return &answer{value: supply}, err
}

func formatCoins(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }

func (e *Explorer) getCirculatingCoins(c *call) (*answer, error) {
	state, err := currentState(c.view)
	if err != nil {
		return nil, err
	}
	inBillion, err := c.boolean("in_billion", false)
	if err != nil {
		return nil, err
	}
	if inBillion {
		return plainText(formatCoins(math.Round(coins(state.Supply)/1e9*100) / 100)), nil
	}
	return plainText(formatCoins(coins(state.Supply))), nil
}

func (e *Explorer) getTotalCoins(c *call) (*answer, error) {
	state, err := currentState(c.view)
	if err != nil {
		return nil, err
	}
	return plainText(formatCoins(coins(state.Supply))), nil
}

func (e *Explorer) getBlockReward(c *call) (*answer, error) {
	state, err := currentState(c.view)
	if err != nil {
		return nil, err
	}
	stringOnly, err := c.boolean("stringOnly", false)
	if err != nil {
		return nil, err
	}
	reward := coins(coinbasemanager.BlockSubsidy(e.params, state.CursorDAAScore))
	if stringOnly {
		return plainText(formatCoins(reward)), nil
	}
	// The coin has no development fee: the miner gets all of it.
	return &answer{value: map[string]float64{"blockreward": reward, "minerreward": reward, "devreward": 0}}, nil
}

type reductionJSON struct {
	Timestamp int64   `json:"nextHalvingTimestamp"`
	Date      string  `json:"nextHalvingDate"`
	Amount    float64 `json:"nextHalvingAmount"`
}

func (e *Explorer) reductionAfter(daaScore uint64) *reductionJSON {
	at, reward, exists := coinbasemanager.NextBlockSubsidyChange(e.params, daaScore)
	if !exists {
		return nil
	}
	when := time.Now().Add(time.Duration(float64(at-daaScore) / e.blocksPerSecond() * float64(time.Second))).UTC()
	return &reductionJSON{Timestamp: when.Unix(), Date: when.Format("2006-01-02 15:04:05 UTC"), Amount: coins(reward)}
}

func (e *Explorer) getHalving(c *call) (*answer, error) {
	state, err := currentState(c.view)
	if err != nil {
		return nil, err
	}
	reduction := e.reductionAfter(state.CursorDAAScore)
	if reduction == nil {
		return nil, notFound("The block reward does not change any more")
	}
	switch c.text("field", "") {
	case "nextHalvingTimestamp":
		return plainText(strconv.FormatInt(reduction.Timestamp, 10)), nil
	case "nextHalvingDate":
		return plainText(reduction.Date), nil
	case "nextHalvingAmount":
		return plainText(formatCoins(reduction.Amount)), nil
	}
	return &answer{value: reduction}, nil
}

func (e *Explorer) getHashrate(c *call) (*answer, error) {
	stringOnly, err := c.boolean("stringOnly", false)
	if err != nil {
		return nil, err
	}
	info, err := e.dagInfo(c.Context())
	if err != nil {
		return nil, err
	}
	hashrate := e.hashesPerSecond(info.Difficulty) / 1e12
	if stringOnly {
		return plainText(formatCoins(hashrate)), nil
	}
	return &answer{value: map[string]float64{"hashrate": hashrate}, fromNode: true}, nil
}

func (e *Explorer) getMaxHashrate(c *call) (*answer, error) {
	state, err := currentState(c.view)
	if err != nil {
		return nil, err
	}
	highest := state.HighestDifficulty
	if highest == nil {
		return nil, notFound("There is no block yet")
	}
	return &answer{value: map[string]any{
		"hashrate": e.hashesPerSecond(highest.Difficulty) / 1e12,
		"blockheader": map[string]any{
			"hash": highest.Hash, "timestamp": time.UnixMilli(highest.Time).UTC().Format("2006-01-02T15:04:05.000Z"),
			"difficulty": highest.Difficulty, "daaScore": highest.DAAScore, "blueScore": highest.BlueScore,
		},
	}}, nil
}

func hashedID(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

// getHealth is for monitoring: it fails when what the explorer shows is out of date.
func (e *Explorer) getHealth(c *call) (*answer, error) {
	state, err := c.view.State()
	if err != nil {
		return nil, err
	}
	atTip, problem := e.indexer.status()
	if state == nil || state.Importing || !atTip && time.Since(time.UnixMilli(state.CursorTime)) > maxIndexAge {
		if problem == "" {
			problem = "it is catching up"
		}
		return nil, &apiError{status: http.StatusInternalServerError, message: "The index is not up to date: " + problem}
	}
	info, err := e.nodeInfo(c.Context())
	if err != nil {
		return nil, err
	}
	node := map[string]any{
		"isSynced": info.IsSynced, "isUtxoIndexed": info.IsUtxoIndexed, "p2pId": hashedID(info.P2PID),
		"serverVersion": info.ServerVersion,
	}
	servers := map[string]any{"htndHost": "NODE_1"}
	for k, value := range node {
		servers[k] = value
	}
	return &answer{value: map[string]any{"htndServers": []any{servers}, "nodes": []any{node}}, fromNode: true}, nil
}

func (e *Explorer) getNode(c *call) (*answer, error) {
	info, err := e.nodeInfo(c.Context())
	if err != nil {
		return nil, err
	}
	return &answer{value: map[string]any{
		"mempoolSize": strconv.FormatUint(info.MempoolSize, 10), "serverVersion": info.ServerVersion,
		"isUtxoIndexed": info.IsUtxoIndexed, "isSynced": info.IsSynced, "p2pIdHashed": hashedID(info.P2PID),
	}, fromNode: true}, nil
}

type mempoolEntryJSON struct {
	Fee         string                `json:"fee"`
	Transaction *blockTransactionJSON `json:"transaction"`
	IsOrphan    bool                  `json:"isOrphan"`
}

func (e *Explorer) getMempoolEntries(c *call) (*answer, error) {
	includeOrphans, err := c.boolean("IncludeOrphanPool", false)
	if err != nil {
		return nil, err
	}
	filter, err := c.boolean("FilterTransactionPool", false)
	if err != nil {
		return nil, err
	}
	response, err := nodeCall(c.Context(), e.node, func(client *rpcclient.RPCClient) (*appmessage.GetMempoolEntriesResponseMessage, error) {
		return client.GetMempoolEntries(includeOrphans, filter)
	})
	if err != nil {
		return nil, nodeError(err, http.StatusBadRequest)
	}
	entries := make([]*mempoolEntryJSON, 0, len(response.Entries))
	for _, entry := range response.Entries {
		transaction, err := appmessage.RPCTransactionToDomainTransaction(entry.Transaction)
		if err != nil {
			return nil, err
		}
		id := Hash{}
		if entry.Transaction.VerboseData != nil {
			if id, err = ParseHash(entry.Transaction.VerboseData.TransactionID); err != nil {
				return nil, err
			}
		}
		rendered := e.renderBlockTransaction(id, &signedTransaction{DomainTransaction: transaction}, Hash{}, 0)
		rendered.VerboseData.BlockHash, rendered.VerboseData.BlockTime = "", ""
		entries = append(entries, &mempoolEntryJSON{
			Fee: strconv.FormatUint(entry.Fee, 10), Transaction: &rendered, IsOrphan: entry.IsOrphan,
		})
	}
	return &answer{value: map[string]any{"entries": entries}, fromNode: true}, nil
}

func (e *Explorer) getPrice(c *call) (*answer, error) {
	price, ok := e.prices.current()
	if !ok {
		return nil, notFound("This explorer knows no price for %s", e.params.Ticker())
	}
	stringOnly, err := c.boolean("stringOnly", false)
	if err != nil {
		return nil, err
	}
	if stringOnly {
		return plainText(formatCoins(price)), nil
	}
	return &answer{value: map[string]float64{"price": price}, maxAge: 10}, nil
}

func (e *Explorer) getMarketCap(c *call) (*answer, error) {
	price, ok := e.prices.current()
	if !ok {
		return nil, notFound("This explorer knows no price for %s", e.params.Ticker())
	}
	state, err := currentState(c.view)
	if err != nil {
		return nil, err
	}
	stringOnly, err := c.boolean("stringOnly", false)
	if err != nil {
		return nil, err
	}
	marketCap := math.Round(coins(state.Supply) * price)
	if !stringOnly {
		return &answer{value: map[string]float64{"marketcap": marketCap}, maxAge: 10}, nil
	}
	if marketCap < 1e9 {
		return plainText(strconv.FormatFloat(marketCap/1e6, 'f', 1, 64) + "M"), nil
	}
	return plainText(strconv.FormatFloat(marketCap/1e9, 'f', 1, 64) + "B"), nil
}

func (e *Explorer) getVersion(*call) (*answer, error) {
	names := []string{}
	for _, endpoint := range e.endpoints() {
		names = append(names, endpoint.method+" "+endpoint.path)
	}
	return &answer{value: map[string]any{"version": version.Version(), "endpoints": names}, maxAge: 60}, nil
}

func (e *Explorer) getVirtualChainBlueScore(c *call) (*answer, error) {
	info, err := e.dagInfo(c.Context())
	if err != nil {
		return nil, err
	}
	return &answer{value: map[string]uint64{"blueScore": info.BlueScore}, fromNode: true}, nil
}

type acceptedIDsJSON struct {
	AcceptingBlockHash     string   `json:"acceptingBlockHash"`
	AcceptedTransactionIDs []string `json:"acceptedTransactionIds"`
}

func (e *Explorer) getChainFromBlock(c *call) (*answer, error) {
	startHash, err := ParseHash(c.text("startHash", ""))
	if err != nil {
		return nil, badRequest("startHash has to be a block's hash")
	}
	includeIDs, err := c.boolean("includeAcceptedTransactionIds", true)
	if err != nil {
		return nil, err
	}
	response, err := nodeCall(c.Context(), e.node, func(client *rpcclient.RPCClient) (*appmessage.GetVirtualSelectedParentChainFromBlockResponseMessage, error) {
		return client.GetVirtualSelectedParentChainFromBlock(startHash.String(), includeIDs)
	})
	if err != nil {
		return nil, nodeError(err, http.StatusBadRequest)
	}
	accepted := []*acceptedIDsJSON{}
	for _, ids := range response.AcceptedTransactionIDs {
		accepted = append(accepted, &acceptedIDsJSON{AcceptingBlockHash: ids.AcceptingBlockHash, AcceptedTransactionIDs: ids.AcceptedTransactionIDs})
	}
	return &answer{value: map[string]any{
		"removedChainBlockHashes": response.RemovedChainBlockHashes, "addedChainBlockHashes": response.AddedChainBlockHashes,
		"acceptedTransactionIds": accepted,
	}, fromNode: true}, nil
}

// emissionYears is how far ahead the plan of the rewards goes.
const emissionYears = 20

type emissionJSON struct {
	Year uint64 `json:"year"`
	// BlockReward is what a block pays from the beginning of the year.
	BlockReward uint64 `json:"blockReward"`
	// Supply is all coins at the end of the year, if blocks come at the rate the network aims for.
	Supply uint64 `json:"supply"`
}

func (e *Explorer) getEmission(*call) (*answer, error) {
	result := make([]emissionJSON, emissionYears)
	launch := e.params.DeflationaryPhaseDaaScore
	supply := launch * e.params.PreDeflationaryPhaseBaseSubsidy
	for i := range result {
		reward := coinbasemanager.BlockSubsidy(e.params, launch+uint64(i)*e.blocksPerYear())
		supply += reward * e.blocksPerYear()
		result[i] = emissionJSON{Year: uint64(i) + 1, BlockReward: reward, Supply: supply}
	}
	return &answer{value: result, maxAge: 3600}, nil
}

// networkJSON is what does not change while the explorer runs, for a site that shows any network.
type networkJSON struct {
	Name            string  `json:"name"`
	Title           string  `json:"title"`
	Ticker          string  `json:"ticker"`
	Website         string  `json:"website"`
	AddressPrefix   string  `json:"addressPrefix"`
	GenesisHash     string  `json:"genesisHash"`
	BlocksPerSecond float64 `json:"blocksPerSecond"`
	SompiPerCoin    uint64  `json:"sompiPerCoin"`
	MaxSupply       uint64  `json:"maxSupply"`
	MaxBlockMass    uint64  `json:"maxBlockMass"`
	// CoinbaseMaturity is how many blocks a mining reward waits until a block may spend it.
	CoinbaseMaturity uint64 `json:"coinbaseMaturity"`
	// InputMinAge is how many blocks old coins must be before nodes with default settings accept and relay
	// a transaction that spends them. For mining rewards it counts after CoinbaseMaturity.
	InputMinAge      uint64 `json:"inputMinAge"`
	FinalityDepth    uint64 `json:"finalityDepth"`
	PruningDepth     uint64 `json:"pruningDepth"`
	DifficultyWindow int    `json:"difficultyWindow"`
	MaxBlockParents  int    `json:"maxBlockParents"`
	P2PPort          string `json:"p2pPort"`
	RPCPort          string `json:"rpcPort"`
	IsFork           bool   `json:"isFork"`
}

func (e *Explorer) network() *networkJSON {
	network := &networkJSON{
		Name: e.params.Name, Title: "QuantumDAG", Ticker: e.params.Ticker(), AddressPrefix: e.params.Prefix.String(),
		GenesisHash: e.params.GenesisHash.String(), BlocksPerSecond: e.blocksPerSecond(),
		SompiPerCoin: constants.SompiPerQuantumDAG, MaxSupply: maxSupply(e.params, e.blocksPerYear()),
		MaxBlockMass: e.params.MaxBlockMass, CoinbaseMaturity: e.params.BlockCoinbaseMaturity,
		InputMinAge:   mempool.DefaultConfig(e.params).InputMinAgeDAAScore,
		FinalityDepth: e.params.FinalityDepth(), PruningDepth: e.params.PruningDepth(),
		DifficultyWindow: e.params.DifficultyAdjustmentWindowSize, MaxBlockParents: int(e.params.MaxBlockParents),
		P2PPort: e.params.DefaultPort, RPCPort: e.params.RPCPort,
	}
	if definition := e.params.Definition; definition != nil {
		network.Title, network.Website, network.IsFork = definition.Name, definition.Website, true
	}
	return network
}

type overviewJSON struct {
	Network *networkJSON `json:"network"`

	BlueScore    uint64  `json:"blueScore"`
	DAAScore     uint64  `json:"daaScore"`
	Time         int64   `json:"time"` // of the last chain block
	Difficulty   float64 `json:"difficulty"`
	Hashrate     float64 `json:"hashrate"` // hashes per second
	Supply       uint64  `json:"supply"`
	BlockReward  uint64  `json:"blockReward"`
	Blocks       uint64  `json:"blocks"`
	Transactions uint64  `json:"transactions"`
	Payments     uint64  `json:"payments"` // the transactions that are no coinbases
	Addresses    uint64  `json:"addresses"`
	MempoolSize  uint64  `json:"mempoolSize"`

	NextReduction *reductionJSON `json:"nextReduction"`
	Price         *float64       `json:"price"`

	Index *indexJSON `json:"index"`
	// MakesForks is whether the website can offer to make a fork.
	MakesForks bool `json:"makesForks"`
}

type indexJSON struct {
	IsReady bool   `json:"isReady"`
	IsAtTip bool   `json:"isAtTip"`
	Problem string `json:"problem"`
	// HistoryStart is the time from which the history is whole. 0 when it is whole from genesis.
	HistoryStart int64  `json:"historyStart"`
	Gaps         []Gap  `json:"gaps"`
	Bytes        uint64 `json:"bytes"`
}

func (e *Explorer) overview(ctx context.Context, view *View) (*overviewJSON, error) {
	atTip, problem := e.indexer.status()
	result := &overviewJSON{Network: e.network(), MakesForks: e.config.MakesForks, Index: &indexJSON{IsAtTip: atTip, Problem: problem, Gaps: []Gap{}, Bytes: e.store.SizeOnDisk()}}
	if price, ok := e.prices.current(); ok {
		result.Price = &price
	}
	state, err := view.State()
	if err != nil {
		return nil, err
	}
	if state != nil {
		result.Index.IsReady = !state.Importing
		for _, gap := range state.Gaps {
			if gap.ToDAAScore > 0 {
				result.Index.Gaps = append(result.Index.Gaps, gap)
				result.Index.HistoryStart = gap.ToTime
			}
		}
		result.BlueScore, result.DAAScore, result.Time = state.CursorBlueScore, state.CursorDAAScore, state.CursorTime
		result.Supply, result.Blocks = state.Supply, state.Blocks
		result.Transactions, result.Payments, result.Addresses = state.Transactions, state.Payments, state.Addresses
		result.BlockReward = coinbasemanager.BlockSubsidy(e.params, state.CursorDAAScore)
		result.NextReduction = e.reductionAfter(state.CursorDAAScore)
	}
	// The page is still worth having without the node's part.
	if info, err := e.dagInfo(ctx); err == nil {
		result.Difficulty, result.Hashrate = info.Difficulty, e.hashesPerSecond(info.Difficulty)
	} else if !errors.Is(err, ErrNodeUnavailable) {
		return nil, err
	}
	if info, err := e.nodeInfo(ctx); err == nil {
		result.MempoolSize = info.MempoolSize
	}
	return result, nil
}

func (e *Explorer) getOverview(c *call) (*answer, error) {
	overview, err := e.overview(c.Context(), c.view)
	return &answer{value: overview}, err
}

type statsPointJSON struct {
	Time         int64   `json:"time"` // its start
	Blocks       uint64  `json:"blocks"`
	RedBlocks    uint64  `json:"redBlocks"`
	ChainBlocks  uint64  `json:"chainBlocks"`
	Transactions uint64  `json:"transactions"`
	Payments     uint64  `json:"payments"` // the transactions that are no coinbases
	Fees         uint64  `json:"fees"`
	Hashrate     float64 `json:"hashrate"` // hashes per second, on average
	Supply       uint64  `json:"supply"`
}

// getStats sums the hours up into steps of an hour or a day.
func (e *Explorer) getStats(c *call) (*answer, error) {
	days, err := c.number("days", 7, 1, 3660)
	if err != nil {
		return nil, err
	}
	step := uint32(24)
	switch c.text("step", "day") {
	case "hour":
		step = 1
		if days > 60 {
			return nil, badRequest("60 days is the most there is by the hour")
		}
	case "day":
	default:
		return nil, badRequest("step has to be hour or day")
	}
	now := uint32(time.Now().UnixMilli() / millisecondsPerHour)
	first := (now/step + 1) * step
	if first -= uint32(days) * 24; first > now {
		first = 0
	}
	hours, err := c.view.Hours(first, now)
	if err != nil {
		return nil, err
	}
	points := []*statsPointJSON{}
	difficulties := uint64(0)
	finish := func() {
		if len(points) > 0 {
			last := points[len(points)-1]
			if last.Blocks > 0 {
				last.Hashrate = e.hashesPerSecond(float64(difficulties) / float64(last.Blocks))
			}
		}
	}
	for _, hour := range hours {
		start := int64(hour.Hour/step*step) * millisecondsPerHour
		if len(points) == 0 || points[len(points)-1].Time != start {
			finish()
			difficulties = 0
			points = append(points, &statsPointJSON{Time: start})
		}
		point := points[len(points)-1]
		point.Blocks += hour.Blocks
		point.RedBlocks += hour.RedBlocks
		point.ChainBlocks += hour.ChainBlocks
		point.Transactions += hour.Transactions
		point.Payments += hour.Payments
		point.Fees += hour.Fees
		point.Supply = hour.Supply
		difficulties += hour.DifficultySum
	}
	finish()
	return &answer{value: points, maxAge: 10}, nil
}

type searchResultJSON struct {
	Type string `json:"type"` // block, transaction, address or empty
	ID   string `json:"id"`
}

// search tells what a text someone typed names: a block, a transaction, an address or a blue score.
func (e *Explorer) search(c *call) (*answer, error) {
	text := strings.TrimSpace(c.text("q", ""))
	if len(text) > 500 {
		return nil, badRequest("That is too long to be anything the explorer knows")
	}
	found := func(kind, id string) (*answer, error) {
		return &answer{value: &searchResultJSON{Type: kind, ID: id}, maxAge: 1}, nil
	}
	if hash, err := ParseHash(strings.ToLower(text)); err == nil {
		block, _, err := e.findBlock(c, hash, false)
		if err != nil && !errors.Is(err, ErrNodeUnavailable) {
			return nil, err
		}
		if block != nil {
			return found("block", hash.String())
		}
		transaction, _, err := e.findTransaction(c, hash)
		if err != nil {
			return nil, err
		}
		if transaction != nil {
			return found("transaction", hash.String())
		}
		return found("", "")
	}
	if score, err := strconv.ParseUint(strings.ReplaceAll(strings.ReplaceAll(text, ",", ""), " ", ""), 10, 63); err == nil {
		// The chain block of that height, or the block after it
		for _, list := range []func(uint64, uint64, bool, int) ([]ScoredHash, error){c.view.ChainByBlueScore, c.view.BlocksByBlueScore} {
			hashes, err := list(score, score, false, 1)
			if err != nil {
				return nil, err
			}
			if len(hashes) > 0 {
				return found("block", hashes[0].Hash.String())
			}
		}
		return found("", "")
	}
	address := strings.ToLower(text)
	if !strings.Contains(address, ":") {
		address = e.params.Prefix.String() + ":" + address
	}
	if _, err := e.parseAddress(address); err == nil {
		return found("address", address)
	}
	for tagged, tag := range e.config.Tags {
		if strings.EqualFold(tag, text) {
			return found("address", tagged)
		}
	}
	return found("", "")
}
