package bridge

// The stratum dialect spoken here is the one of the kaspa and Hoosat stratum bridges, which is what
// Hoohash miners implement: newline-delimited JSON-RPC, EthereumStratum/1.0.0 style subscribe, and
// mining.notify carrying the pre-PoW hash and timestamp instead of a coinbase to assemble.

const jsonRPCVersion = "2.0"

const (
	methodSubscribe           = "mining.subscribe"
	methodExtranonceSubscribe = "mining.extranonce.subscribe"
	methodAuthorize           = "mining.authorize"
	methodSubmit              = "mining.submit"
	methodNotify              = "mining.notify"
	methodSetDifficulty       = "mining.set_difficulty"
	// methodSetExtranonce has no "mining." prefix in the Hoosat bridge, and miners match on it.
	methodSetExtranonce = "set_extranonce"
)

// request is a message from a miner. The id may be a number, a string or null.
type request struct {
	ID     any    `json:"id"`
	Method string `json:"method"`
	Params []any  `json:"params"`
}

// response answers a request. Error is null on success and [code, message, data] on failure.
type response struct {
	ID     any   `json:"id"`
	Result any   `json:"result"`
	Error  []any `json:"error"`
}

// notification is a message the bridge sends unprompted.
type notification struct {
	ID      any    `json:"id"`
	Version string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  []any  `json:"params"`
}

// Error replies, with the codes and messages miners of the Hoosat bridge already recognize.
var (
	errIncorrectData = []any{20, "Incorrect submission data.", nil}
	errIncorrectPoW  = []any{20, "Incorrect proof of work hash", nil}
	errUnknownMethod = []any{20, "Unknown method", nil}
	errStaleShare    = []any{21, "Job not found", nil}
	errDuplicate     = []any{22, "Duplicate share submitted", nil}
	errLowDifficulty = []any{23, "Invalid difficulty", nil}
	errUnauthorized  = []any{24, "Unauthorized worker", nil}
	errNotSubscribed = []any{25, "Not subscribed", nil}
)
