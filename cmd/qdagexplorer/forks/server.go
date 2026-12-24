// Package forks makes the packages for forks of QuantumDAG: visitors describe their network, and get the programs, the
// network's definition and scripts to start it. The pages for that are in cmd/qdagexplorer/site.
package forks

import (
	"encoding/json"
	"math/big"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/pkg/errors"
)

const (
	maxRequestSize = 64 * 1024
	// maxDownloads bounds the packages sent at the same time, each of which can take downloadTimeout.
	maxDownloads    = 64
	downloadTimeout = 30 * time.Minute
	requestTimeout  = 20 * time.Second
	// emissionYears is how many years the site shows of the supply.
	emissionYears = 20
)

// forkRequest is what the form sends. Amounts are decimal texts, in coins, because JavaScript's numbers do not
// hold every amount.
type forkRequest struct {
	Name                   string   `json:"name"`
	ID                     string   `json:"id"`
	Ticker                 string   `json:"ticker"`
	AddressPrefix          string   `json:"addressPrefix"`
	Website                string   `json:"website"`
	GenesisMessage         string   `json:"genesisMessage"`
	BlockReward            string   `json:"blockReward"`
	YearlyReductionPercent string   `json:"yearlyReductionPercent"`
	LaunchBlocks           string   `json:"launchBlocks"`
	LaunchBlockReward      string   `json:"launchBlockReward"`
	P2PPort                string   `json:"p2pPort"`
	RPCPort                string   `json:"rpcPort"`
	SeedNodes              []string `json:"seedNodes"`
	DNSSeeds               []string `json:"dnsSeeds"`
	// StartTime is in milliseconds, and 0 means now.
	StartTime int64 `json:"startTime"`
}

type problems []*dagconfig.NetworkDefinitionError

func (p *problems) add(field, message string) {
	*p = append(*p, &dagconfig.NetworkDefinitionError{Field: field, Message: message})
}

// parseDecimal returns the decimal number in text times scale. The result has to be a whole number.
func parseDecimal(text string, scale int64) (uint64, bool) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 40 || strings.Trim(text, "0123456789.") != "" {
		return 0, false
	}
	value, ok := new(big.Rat).SetString(text)
	if !ok {
		return 0, false
	}
	value.Mul(value, new(big.Rat).SetInt64(scale))
	if !value.IsInt() || !value.Num().IsUint64() {
		return 0, false
	}
	return value.Num().Uint64(), true
}

func (r *forkRequest) definition(now time.Time) (*dagconfig.NetworkDefinition, problems) {
	var found problems
	number := func(field, text string, scale int64, limit uint64, message string) uint64 {
		value, ok := parseDecimal(text, scale)
		if !ok || value > limit {
			found.add(field, message)
			return 0
		}
		return value
	}
	const (
		amountMessage = "Enter an amount such as 5 or 0.25, with at most 8 decimals."
		portMessage   = "Use a port from 1024 to 65535."
	)

	definition := dagconfig.NewNetworkDefinition()
	definition.Name = strings.TrimSpace(r.Name)
	definition.ID = strings.TrimSpace(r.ID)
	definition.Ticker = strings.TrimSpace(r.Ticker)
	definition.AddressPrefix = strings.TrimSpace(r.AddressPrefix)
	definition.Website = strings.TrimSpace(r.Website)
	definition.GenesisMessage = strings.TrimSpace(r.GenesisMessage)
	definition.BlockReward = number("blockReward", r.BlockReward, constants.SompiPerQuantumDAG, constants.MaxSompi, amountMessage)
	definition.YearlyReductionPermille = number("yearlyReductionPermille", r.YearlyReductionPercent, 10, 1000,
		"Use 0 to 100 percent, with at most 1 decimal.")
	definition.LaunchBlocks = number("launchBlocks", r.LaunchBlocks, 1, constants.MaxSompi, "Enter a whole number of blocks.")
	definition.LaunchBlockReward = number("launchBlockReward", r.LaunchBlockReward, constants.SompiPerQuantumDAG,
		constants.MaxSompi, amountMessage)
	definition.P2PPort = uint16(number("p2pPort", r.P2PPort, 1, 65535, portMessage))
	definition.RPCPort = uint16(number("rpcPort", r.RPCPort, 1, 65535, portMessage))
	definition.SeedNodes = append(definition.SeedNodes, r.SeedNodes...)
	definition.DNSSeeds = append(definition.DNSSeeds, r.DNSSeeds...)
	definition.GenesisTimestamp = r.StartTime
	if r.StartTime == 0 {
		definition.GenesisTimestamp = now.UnixMilli()
	}

	// One message a field, and what could not be read goes first: its value above is not what was entered.
	reported := make(map[string]bool)
	all := append(append(found, definition.Validate()...), definition.ValidateLaunch(now)...)
	found = nil
	for _, problem := range all {
		if !reported[problem.Field] {
			reported[problem.Field] = true
			found = append(found, problem)
		}
	}
	return definition, found
}

type supplyAfter struct {
	Years int    `json:"years"`
	Coins string `json:"coins"`
}

// forkResponse describes a fork. Definition is a text, for the page to hand back unchanged.
type forkResponse struct {
	Problems    problems      `json:"problems"`
	Definition  string        `json:"definition,omitempty"`
	Name        string        `json:"name,omitempty"`
	Ticker      string        `json:"ticker,omitempty"`
	NetworkName string        `json:"networkName,omitempty"`
	StartTime   int64         `json:"startTime,omitempty"`
	LaunchCoins string        `json:"launchCoins,omitempty"`
	Supply      []supplyAfter `json:"supply,omitempty"`
	FinalSupply string        `json:"finalSupply,omitempty"`
	Endless     bool          `json:"endless"`
}

// wholeCoins formats sompi as whole coins, in groups of three digits.
func wholeCoins(sompi uint64) string {
	digits := new(big.Int).SetUint64(sompi / constants.SompiPerQuantumDAG).String()
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}

func describe(definition *dagconfig.NetworkDefinition) (*forkResponse, error) {
	formatted, err := formatDefinition(definition)
	if err != nil {
		return nil, err
	}
	emission := definition.Emission(emissionYears)
	response := &forkResponse{
		Problems: problems{}, Definition: string(formatted), Name: definition.Name, Ticker: definition.Ticker,
		NetworkName: definition.NetworkName(), StartTime: definition.GenesisTimestamp,
		LaunchCoins: wholeCoins(emission.LaunchSupply), FinalSupply: wholeCoins(emission.Final), Endless: emission.Endless,
	}
	for _, years := range []int{1, 5, emissionYears} {
		response.Supply = append(response.Supply, supplyAfter{Years: years, Coins: wholeCoins(emission.SupplyByYear[years])})
	}
	return response, nil
}

type handler struct {
	// packager is nil until the programs are built and compressed.
	packager  atomic.Pointer[packager]
	downloads chan struct{}
	mux       *http.ServeMux
}

// Path is what the paths of all requests about forks start with.
const Path = "/forks/"

// NewHandler answers the requests below Path. It packages the programs in binariesDir, and builds them first when
// source is the directory of the QuantumDAG source. That takes from seconds to minutes, so it goes on in the
// background: until it is done only the downloads are refused.
func NewHandler(binariesDir, source string) http.Handler {
	h := newHandler()
	spawn("forks-prepare", func() {
		if source != "" {
			if err := buildPrograms(source, binariesDir); err != nil {
				log.Errorf("There are no packages for forks: %s", err)
				return
			}
		}
		packager, err := newPackager(binariesDir)
		if err != nil {
			log.Errorf("There are no packages for forks: %s", err)
			return
		}
		h.packager.Store(packager)
		log.Infof("The packages for forks are ready")
	})
	return h
}

func newHandler() *handler {
	h := &handler{downloads: make(chan struct{}, maxDownloads), mux: http.NewServeMux()}
	h.mux.HandleFunc("GET "+Path+"platforms", h.platforms)
	h.mux.HandleFunc("POST "+Path+"create", h.create)
	h.mux.HandleFunc("POST "+Path+"open", h.open)
	h.mux.HandleFunc("POST "+Path+"download", h.download)
	return h
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("Cache-Control", "no-cache")
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestSize)
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(requestTimeout))
	h.mux.ServeHTTP(w, r)
}

// ready returns the packager, or answers that there is none yet.
func (h *handler) ready(w http.ResponseWriter) *packager {
	packager := h.packager.Load()
	if packager == nil {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "The packages are not ready yet. Try again in a few minutes.", http.StatusServiceUnavailable)
	}
	return packager
}

func (h *handler) platforms(w http.ResponseWriter, _ *http.Request) {
	if packager := h.ready(w); packager != nil {
		writeJSON(w, packager.platforms)
	}
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Debugf("Writing a response: %s", err)
	}
}

func (h *handler) respond(w http.ResponseWriter, definition *dagconfig.NetworkDefinition, found problems) {
	if len(found) > 0 {
		writeJSON(w, &forkResponse{Problems: found})
		return
	}
	response, err := describe(definition)
	if err != nil {
		log.Errorf("Describing a fork: %+v", err)
		http.Error(w, "The server could not make this fork.", http.StatusInternalServerError)
		return
	}
	writeJSON(w, response)
}

// create checks the form, and returns the finished definition when nothing is wrong. Nothing is stored: the page
// sends the definition back to download packages.
func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	request := &forkRequest{}
	if err := json.NewDecoder(r.Body).Decode(request); err != nil {
		http.Error(w, "The form could not be read.", http.StatusBadRequest)
		return
	}
	definition, found := request.definition(time.Now())
	h.respond(w, definition, found)
}

// open returns what create did for a definition that was made earlier.
func (h *handler) open(w http.ResponseWriter, r *http.Request) {
	definition, err := dagconfig.ParseNetworkDefinition(r.Body)
	if err != nil {
		http.Error(w, "This is not a "+dagconfig.NetworkDefinitionFilename+" file.", http.StatusBadRequest)
		return
	}
	h.respond(w, definition, definition.Validate())
}

func (h *handler) download(w http.ResponseWriter, r *http.Request) {
	definition, err := dagconfig.ParseNetworkDefinition(strings.NewReader(r.PostFormValue("definition")))
	if err != nil || len(definition.Validate()) > 0 {
		http.Error(w, "The network definition is not valid. Go back and create the fork again.", http.StatusBadRequest)
		return
	}
	packager := h.ready(w)
	if packager == nil {
		return
	}
	platform := packager.platform(r.PostFormValue("platform"))
	if platform == nil {
		http.Error(w, "There is no package for this system.", http.StatusBadRequest)
		return
	}
	select {
	case h.downloads <- struct{}{}:
		defer func() { <-h.downloads }()
	default:
		w.Header().Set("Retry-After", "60")
		http.Error(w, "Too many downloads are running. Try again in a minute.", http.StatusServiceUnavailable)
		return
	}

	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(downloadTimeout))
	w.Header().Set("Content-Type", "application/zip")
	// Validate allows letters and digits only in the ID.
	w.Header().Set("Content-Disposition", `attachment; filename="`+definition.ID+"-"+platform.ID+`.zip"`)
	if err := packager.write(w, definition, platform); err != nil {
		// Mostly visitors who cancel. The connection has to break, or half a package would look complete.
		log.Infof("A download stopped: %s", errors.Cause(err))
		panic(http.ErrAbortHandler)
	}
	log.Infof("Sent a package for %s", platform.Label)
}
