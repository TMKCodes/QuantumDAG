package explorer

import (
	"encoding/json"
	"html/template"
	"net/http"
	"strings"
	"time"
)

func text(name, fallback, description string) parameter {
	return parameter{name: name, kind: "string", fallback: fallback, description: description}
}

func integer(name, fallback, description string) parameter {
	return parameter{name: name, kind: "integer", fallback: fallback, description: description}
}

func boolean(name, fallback, description string) parameter {
	return parameter{name: name, kind: "boolean", fallback: fallback, description: description}
}

func required(p parameter) parameter {
	p.required = true
	return p
}

// endpoints is the whole API. The documentation is made from it too.
func (e *Explorer) endpoints() []*endpoint {
	fields := text("fields", "", "Only these fields, separated by commas. All when empty")
	resolve := text("resolve_previous_outpoints", "no", "Look up the coins the inputs spend: no, light (address, amount and type of signature) or full (the whole output)")
	signatures := boolean("signature_scripts", "true", "Include the inputs' signature scripts, which are most of an answer's size. Those of payments from ordinary addresses are only signatures, and empty unless the explorer runs with --keep-signatures")
	includeTransactions := boolean("includeTransactions", "false", "Include the blocks' transactions")
	stringOnly := boolean("stringOnly", "false", "Answer with the bare value as text")
	after := text("after", "", "The next value of the page before")
	page := integer("page", "1", "The page, from 1")

	return []*endpoint{
		{method: "GET", path: "/info/overview", group: "Network", summary: "Everything an explorer's front page shows, in one answer", handle: e.getOverview, cacheFor: time.Second},
		{method: "GET", path: "/info/blockdag", group: "Network", summary: "The node's view of the DAG", handle: e.getBlockDAG},
		{method: "GET", path: "/info/network", group: "Network", summary: "The same as /info/blockdag", handle: e.getBlockDAG},
		{method: "GET", path: "/info/coinsupply", group: "Network", summary: "Coins in circulation and the most there will be, in sompi", handle: e.getCoinSupply},
		{method: "GET", path: "/info/coinsupply/circulating", group: "Network", summary: "Coins in circulation, as text", parameters: []parameter{boolean("in_billion", "false", "In billions, with two decimals")}, handle: e.getCirculatingCoins},
		{method: "GET", path: "/info/coinsupply/total", group: "Network", summary: "Coins that exist, as text", handle: e.getTotalCoins},
		{method: "GET", path: "/info/blockreward", group: "Network", summary: "What a block pays now, without fees", parameters: []parameter{stringOnly}, handle: e.getBlockReward},
		{method: "GET", path: "/info/halving", group: "Network", summary: "When the block reward changes next, and to what", parameters: []parameter{text("field", "", "Answer with one field as text: nextHalvingTimestamp, nextHalvingDate or nextHalvingAmount")}, handle: e.getHalving},
		{method: "GET", path: "/info/emission", group: "Network", summary: "What a block pays in each of the first 20 years, and the coins at the end of the year", handle: e.getEmission},
		{method: "GET", path: "/info/hashrate", group: "Network", summary: "The network's hashrate in TH/s", parameters: []parameter{stringOnly}, handle: e.getHashrate},
		{method: "GET", path: "/info/hashrate/max", group: "Network", summary: "The highest hashrate the index has seen, in TH/s", handle: e.getMaxHashrate},
		{method: "GET", path: "/info/stats", group: "Network", summary: "Blocks, transactions, fees, hashrate and supply over time", parameters: []parameter{integer("days", "7", "How many days back"), text("step", "day", "hour or day")}, handle: e.getStats, cacheFor: 10 * time.Second},
		{method: "GET", path: "/info/health", group: "Network", summary: "Fails when the index is out of date; for monitoring", handle: e.getHealth},
		{method: "GET", path: "/info/node", group: "Network", summary: "The node behind the explorer", handle: e.getNode},
		{method: "GET", path: "/info/htnd", group: "Network", summary: "The same as /info/node", deprecated: true, handle: e.getNode},
		{method: "GET", path: "/info/mempoolentries", group: "Network", summary: "Transactions that wait to be mined", parameters: []parameter{boolean("IncludeOrphanPool", "false", "Also those whose inputs are not known yet"), boolean("FilterTransactionPool", "false", "Leave out all but the orphans")}, handle: e.getMempoolEntries},
		{method: "GET", path: "/info/virtual-chain-blue-score", group: "Network", summary: "The blue score of the virtual selected parent", handle: e.getVirtualChainBlueScore},
		{method: "GET", path: "/info/get-vscp-from-block", group: "Network", summary: "How the selected chain went on after a block", parameters: []parameter{required(text("startHash", "", "The block to start from")), boolean("includeAcceptedTransactionIds", "true", "Include the accepted transactions' IDs")}, handle: e.getChainFromBlock},
		{method: "GET", path: "/info/price", group: "Network", summary: "The coin's price in dollars, when the operator set a source", parameters: []parameter{stringOnly}, handle: e.getPrice},
		{method: "GET", path: "/info/marketcap", group: "Network", summary: "The market capitalization in dollars, when there is a price", parameters: []parameter{stringOnly}, handle: e.getMarketCap},
		{method: "GET", path: "/info/version", group: "Network", summary: "The explorer's version and its endpoints", handle: e.getVersion},

		{method: "GET", path: "/blocks/{hash}", group: "Blocks", summary: "A block with its transactions", handle: e.getBlock},
		{method: "GET", path: "/blocks", group: "Blocks", summary: "The blocks after a block, in the DAG's order", parameters: []parameter{required(text("lowHash", "", "The block to start from")), boolean("includeBlocks", "false", "Include the blocks and not only their hashes"), includeTransactions}, handle: e.getBlocks},
		{method: "GET", path: "/blocks/latest", group: "Blocks", summary: "Blocks in short, newest first", parameters: []parameter{integer("limit", "50", "Up to 500"), integer("beforeBlueScore", "", "Only blocks below this blue score")}, handle: e.getLatestBlocks},
		{method: "GET", path: "/blocks-from-bluescore", group: "Blocks", summary: "The blocks of one blue score", parameters: []parameter{required(integer("blueScore", "", "The blue score")), includeTransactions}, handle: e.getBlocksFromBlueScore},
		{method: "GET", path: "/blocks-range", group: "Blocks", summary: "The blocks of a range of blue scores, oldest first. At most 10000 scores and 5000 blocks, or 100 and 100 with transactions", parameters: []parameter{required(integer("fromBlueScore", "", "The first blue score")), required(integer("toBlueScore", "", "The last blue score")), includeTransactions, integer("limit", "1000", "Up to 5000")}, handle: e.getBlocksRange},
		{method: "GET", path: "/blocks-range-lightweight", group: "Blocks", summary: "Like /blocks-range, with only the transactions' payloads", parameters: []parameter{required(integer("fromBlueScore", "", "The first blue score")), required(integer("toBlueScore", "", "The last blue score")), integer("limit", "1000", "Up to 5000")}, handle: e.getBlocksRangeLightweight},

		{method: "GET", path: "/transactions/{id}", group: "Transactions", summary: "A transaction and what became of it, also while it waits in the mempool", parameters: []parameter{boolean("inputs", "true", "Include the inputs"), boolean("outputs", "true", "Include the outputs"), resolve}, handle: e.getTransaction},
		{method: "GET", path: "/transactions/latest", group: "Transactions", summary: "Accepted transactions in short, newest first", parameters: []parameter{integer("limit", "25", "Up to 200"), after, boolean("coinbases", "true", "Include the mining rewards")}, handle: e.getLatestTransactions},
		{method: "POST", path: "/transactions/search", group: "Transactions", summary: "Several transactions by ID: up to 1000, or 50 with their inputs looked up", parameters: []parameter{fields, resolve, signatures}, body: `{"transactionIds": ["..."]}`, handle: e.searchTransactions},
		{method: "POST", path: "/transactions", group: "Transactions", summary: "Send a signed transaction to the network", body: `{"transaction": {"version": 0, "inputs": [{"previousOutpoint": {"transactionId": "...", "index": 0}, "signatureScript": "...", "sequence": 0, "sigOpCount": 1}], "outputs": [{"amount": 0, "scriptPublicKey": {"version": 0, "scriptPublicKey": "..."}}], "lockTime": 0, "subnetworkId": "0000000000000000000000000000000000000000"}, "allowOrphan": false}`, handle: e.submitTransaction},

		{method: "GET", path: "/transactions/{id}/inputs/{index}/script", group: "Scripts", summary: "Runs the scripts that let an input spend its coins, and tells what every instruction does to the stack. index counts from 0. In the meanings, x is the item on top of the stack, and a and b are the two on top, b the upper one", handle: e.getInputScript},
		{method: "POST", path: "/scripts/analyze", group: "Scripts", summary: "The same for any scripts, in hex. Both are optional, but one is needed. The run ends before the first instruction that looks at the transaction, such as a signature check. The status is output for an output script alone that needs a signature script to run", body: `{"scriptPublicKey": "...", "version": 0, "signatureScript": "..."}`, handle: e.analyzeScript},

		{method: "GET", path: "/addresses/{address}", group: "Addresses", summary: "An address in short", handle: e.getAddress},
		{method: "GET", path: "/addresses/{address}/balance", group: "Addresses", summary: "An address's balance in sompi", handle: e.getBalance},
		{method: "GET", path: "/addresses/{address}/utxos", group: "Addresses", summary: "An address's unspent outputs, up to 100000", parameters: []parameter{integer("limit", "100000", "Up to 100000")}, handle: e.getUTXOs},
		{method: "GET", path: "/addresses/{address}/history", group: "Addresses", summary: "What each transaction paid the address and took from it, newest first", parameters: []parameter{integer("limit", "25", "Up to 500"), integer("offset", "0", "Skip this many"), after}, handle: e.getHistory},
		{method: "GET", path: "/addresses/{address}/pending", group: "Addresses", summary: "The address's transactions that wait to be mined", handle: e.getPending},
		{method: "GET", path: "/addresses/{address}/balance-history", group: "Addresses", summary: "The balance at the end of each day on which it changed. The date is empty for the balance before the index's history", handle: e.getBalanceHistory},
		{method: "GET", path: "/addresses/{address}/full-transactions", group: "Addresses", summary: "An address's transactions, newest first", parameters: []parameter{integer("limit", "50", "Up to 500"), integer("offset", "0", "Skip this many"), fields, resolve, signatures}, handle: e.getFullTransactions},
		{method: "GET", path: "/addresses/{address}/full-transactions/paged", group: "Addresses", summary: "The same by page", parameters: []parameter{page, integer("items_per_page", "50", "Up to 500"), fields, resolve, signatures}, handle: e.getFullTransactionsPaged},
		{method: "GET", path: "/addresses/{address}/transactions-count", group: "Addresses", summary: "How many accepted transactions touched the address", handle: e.getTransactionsCount},
		{method: "GET", path: "/addresses/{address}/transactions", group: "Addresses", summary: "Which transactions paid the address and which spent that; the last 500", deprecated: true, handle: e.getReceivedAndSpent},
		{method: "GET", path: "/addresses/top", group: "Balances", summary: "The addresses that hold most, with tags and yesterday's balance", parameters: []parameter{page, integer("items_per_page", "50", "Up to 200")}, handle: e.getRichList, cacheFor: 5 * time.Second},
		{method: "GET", path: "/addresses/balances/json", group: "Balances", summary: "Every balance, the largest first", handle: e.getBalancesJSON, cacheFor: time.Minute},
		{method: "GET", path: "/addresses/balances/json/paged", group: "Balances", summary: "The same by page", parameters: []parameter{page, integer("items_per_page", "10", "Up to 1000")}, handle: e.getBalancesJSONPaged, cacheFor: 5 * time.Second},
		{method: "GET", path: "/addresses/balances/csv", group: "Balances", summary: "Every balance as CSV", handle: e.getBalancesCSV, cacheFor: time.Minute},
		{method: "GET", path: "/addresses/balances/csv/paged", group: "Balances", summary: "The same by page", parameters: []parameter{page, integer("items_per_page", "10", "Up to 1000")}, handle: e.getBalancesCSVPaged, cacheFor: 5 * time.Second},
		{method: "GET", path: "/addresses/balances/csv/paged-with-yesterday", group: "Balances", summary: "Balances now and at the end of yesterday (UTC), as CSV", parameters: []parameter{page, integer("items_per_page", "10", "Up to 100")}, handle: e.getBalancesCSVPagedWithYesterday, cacheFor: 5 * time.Second},
		{method: "GET", path: "/addresses/balances/csv/yesterday", group: "Balances", summary: "Of the addresses that hold coins now, the balances at the end of yesterday (UTC), as CSV", handle: e.getBalancesCSVYesterday, cacheFor: time.Minute},
		{method: "GET", path: "/addresses/balances/summary", group: "Balances", summary: "How the coins are spread. top100 is what the 11th to the 100th hold, and so on", handle: e.getBalancesSummary, cacheFor: time.Minute},
		{method: "GET", path: "/addresses/types/summary", group: "Balances", summary: "Holders and coins by the kind of address", handle: e.getAddressTypes, cacheFor: time.Minute},
		{method: "GET", path: "/addresses/tags/csv", group: "Balances", summary: "Names of known addresses, as CSV without a header", handle: e.getTags},

		{method: "GET", path: "/search", group: "Search", summary: "What a text names: a block, a transaction, an address or a blue score", parameters: []parameter{required(text("q", "", "The text"))}, handle: e.search},
		{method: "GET", path: "/ping", group: "Search", summary: "Answers when the server runs", handle: func(*call) (*answer, error) {
			return &answer{value: map[string]string{"serverVersion": "qdagexplorer", "status": "ok"}}, nil
		}},
	}
}

type documentation struct {
	openAPI []byte
	page    []byte
}

type documentedGroup struct {
	Name      string
	Endpoints []*documentedEndpoint
}

type documentedEndpoint struct {
	Method, Path, Summary, Body string
	Parameters                  []documentedParameter
	Deprecated                  bool
}

type documentedParameter struct {
	Name, Kind, Fallback, Description string
	Required                          bool
}

func pathParameters(path string) []string {
	var names []string
	for _, part := range strings.Split(path, "/") {
		if strings.HasPrefix(part, "{") {
			names = append(names, strings.Trim(part, "{}"))
		}
	}
	return names
}

func newDocumentation(e *Explorer, endpoints []*endpoint) *documentation {
	paths := map[string]map[string]any{}
	var groups []*documentedGroup
	for _, endpoint := range endpoints {
		if len(groups) == 0 || groups[len(groups)-1].Name != endpoint.group {
			groups = append(groups, &documentedGroup{Name: endpoint.group})
		}
		documented := &documentedEndpoint{
			Method: endpoint.method, Path: endpoint.path, Summary: endpoint.summary, Body: endpoint.body, Deprecated: endpoint.deprecated,
		}
		parameters := []any{}
		for _, name := range pathParameters(endpoint.path) {
			parameters = append(parameters, map[string]any{"name": name, "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
		}
		for _, p := range endpoint.parameters {
			documented.Parameters = append(documented.Parameters, documentedParameter{p.name, p.kind, p.fallback, p.description, p.required})
			parameters = append(parameters, map[string]any{
				"name": p.name, "in": "query", "required": p.required, "description": p.description,
				"schema": map[string]any{"type": p.kind},
			})
		}
		groups[len(groups)-1].Endpoints = append(groups[len(groups)-1].Endpoints, documented)

		operation := map[string]any{
			"tags": []string{endpoint.group}, "summary": endpoint.summary, "parameters": parameters,
			"deprecated": endpoint.deprecated,
			"responses": map[string]any{
				"200":     map[string]any{"description": "The answer"},
				"default": map[string]any{"description": `An error, as {"detail": "..."}`},
			},
		}
		if endpoint.body != "" {
			operation["requestBody"] = map[string]any{"required": true, "content": map[string]any{
				"application/json": map[string]any{"example": json.RawMessage(endpoint.body)},
			}}
		}
		if paths[endpoint.path] == nil {
			paths[endpoint.path] = map[string]any{}
		}
		paths[endpoint.path][strings.ToLower(endpoint.method)] = operation
	}
	title := e.network().Title
	openAPI, err := json.Marshal(map[string]any{
		"openapi": "3.0.3", "info": map[string]any{"title": title + " explorer API", "version": "1"}, "paths": paths,
	})
	if err != nil {
		panic(err) // It is made of constants
	}
	var page strings.Builder
	err = documentationPage.Execute(&page, map[string]any{"Title": title, "Prefix": e.params.Prefix.String(), "Groups": groups})
	if err != nil {
		panic(err)
	}
	return &documentation{openAPI: openAPI, page: []byte(page.String())}
}

func (d *documentation) serveOpenAPI(writer http.ResponseWriter, request *http.Request) {
	writeBody(writer, request, http.StatusOK, "application/json", d.openAPI)
}

func (d *documentation) servePage(writer http.ResponseWriter, request *http.Request) {
	writeBody(writer, request, http.StatusOK, "text/html; charset=utf-8", d.page)
}

var documentationPage = template.Must(template.New("docs").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} explorer API</title>
<style>
:root { color-scheme: light dark; --page: #f0f1f9; --sheet: #fff; --ink: #1a1446; }
@media (prefers-color-scheme: dark) { :root { --page: #130f2e; --sheet: #1e1945; --ink: #f0eefe; } }
body { margin: 0; background: var(--page); color: var(--ink); font: 16px/1.5 "Segoe UI", system-ui, sans-serif; }
main { max-width: 60rem; margin: 0 auto; padding: 2rem 1rem 6rem; }
h1, h2 { font-family: Bahnschrift, "DIN Alternate", "Segoe UI", sans-serif; line-height: 1.1; }
h1 { font-size: 2.6rem; margin: 0 0 .5rem; }
h2 { margin: 3rem 0 .5rem; }
article { background: var(--sheet); padding: 1rem 1.25rem; margin: .5rem 0; border-radius: 8px; }
article p { margin: .25rem 0 0; }
code { font-family: Consolas, Menlo, monospace; overflow-wrap: anywhere; }
.old { opacity: .6; }
dl { display: grid; grid-template-columns: minmax(9rem, auto) 1fr; gap: .25rem 1rem; margin: .75rem 0 0; font-size: .95rem; }
dt, dd { margin: 0; }
pre { overflow-x: auto; background: var(--page); padding: .5rem .75rem; }
@media (max-width: 40rem) { dl { grid-template-columns: 1fr; } dd { margin-bottom: .5rem; } }
</style>
</head>
<body>
<main>
<h1>{{.Title}} explorer API</h1>
<p>Amounts are in sompi; 100,000,000 sompi are one coin. Times are milliseconds since 1970. Addresses start with
<code>{{.Prefix}}:</code>. An error is <code>{"detail": "..."}</code>. The same as data: <a href="openapi.json">openapi.json</a>.</p>
{{range .Groups}}<h2>{{.Name}}</h2>
{{range .Endpoints}}<article{{if .Deprecated}} class="old"{{end}}>
<code><strong>{{.Method}}</strong> {{.Path}}</code>
<p>{{.Summary}}{{if .Deprecated}} (kept for old clients){{end}}</p>
{{if .Parameters}}<dl>{{range .Parameters}}<dt><code>{{.Name}}</code></dt><dd>{{.Description}}{{if .Required}}. Required{{end}}{{if .Fallback}}. {{.Fallback}} if not given{{end}}</dd>{{end}}</dl>{{end}}
{{if .Body}}<pre><code>{{.Body}}</code></pre>{{end}}
</article>
{{end}}{{end}}
<h2>Live</h2>
<article><code><strong>GET</strong> /live</code>
<p>Server-sent events: <code>block</code> for every new block, <code>chain</code> for what the selected chain merged or dropped,
<code>overview</code> once a second with the answer of /info/overview.</p></article>
<article><code>Socket.IO at /ws/socket.io</code>
<p>Send <code>join-room</code> with <code>blocks</code>, <code>blockdag</code>, <code>bluescore</code> or <code>coinsupply</code> to get
<code>new-block</code>, <code>blockdag</code>, <code>bluescore</code> and <code>coinsupply</code>. Send <code>last-blocks</code> to get the last ten blocks.</p></article>
</main>
</body>
</html>
`))
