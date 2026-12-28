package explorer

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/network/rpcclient"
	"github.com/pkg/errors"
)

const (
	maxSearchedTransactions = 1000
	maxResolvedTransactions = 50
)

func sortBlocks(blocks []*blockSummaryJSON) {
	slices.SortStableFunc(blocks, func(a, b *blockSummaryJSON) int {
		return cmp.Or(cmp.Compare(b.BlueScore, a.BlueScore), cmp.Compare(b.Timestamp, a.Timestamp), cmp.Compare(a.Hash, b.Hash))
	})
}

// nodeError passes on what the node said is wrong with a request.
func nodeError(err error, status int) error {
	if errors.Is(err, ErrNodeUnavailable) {
		return err
	}
	message := strings.TrimSuffix(err.Error(), ": "+rpcclient.ErrRPC.Error())
	return &apiError{status: status, message: message}
}

func transactionOptionsOf(c *call) (*transactionOptions, error) {
	options := &transactionOptions{inputs: true, outputs: true, resolve: c.text("resolve_previous_outpoints", "no")}
	if options.resolve != "no" && options.resolve != "light" && options.resolve != "full" {
		return nil, badRequest("resolve_previous_outpoints has to be no, light or full")
	}
	if fields := c.text("fields", ""); fields != "" {
		options.fields = strings.Split(fields, ",")
	}
	var err error
	options.signatureScripts, err = c.boolean("signature_scripts", true)
	return options, err
}

// findTransaction looks for a transaction in the index, among the blocks the chain has not merged yet and in the
// node's mempool, in this order.
func (e *Explorer) findTransaction(c *call, id Hash) (transaction *Transaction, isInMempool bool, err error) {
	transaction, err = c.view.Transaction(id)
	if err != nil {
		return nil, false, err
	}
	if transaction != nil {
		return transaction, false, nil
	}
	if transaction := e.tips.transaction(id); transaction != nil {
		return transaction, false, nil
	}
	response, err := nodeCall(c.Context(), e.node, func(client *rpcclient.RPCClient) (*appmessage.GetMempoolEntryResponseMessage, error) {
		return client.GetMempoolEntry(id.String(), true, false)
	})
	if errors.Is(err, ErrNodeUnavailable) {
		return nil, false, err
	}
	if err != nil || response.Entry == nil {
		return nil, false, nil
	}
	body, err := appmessage.RPCTransactionToDomainTransaction(response.Entry.Transaction)
	if err != nil {
		return nil, false, err
	}
	return &Transaction{ID: id, Body: &signedTransaction{DomainTransaction: body}}, true, nil
}

func (e *Explorer) getTransaction(c *call) (*answer, error) {
	id, err := c.hash("id")
	if err != nil {
		return nil, err
	}
	options, err := transactionOptionsOf(c)
	if err != nil {
		return nil, err
	}
	options.spentBy = true
	if options.inputs, err = c.boolean("inputs", true); err != nil {
		return nil, err
	}
	if options.outputs, err = c.boolean("outputs", true); err != nil {
		return nil, err
	}
	transaction, isInMempool, err := e.findTransaction(c, id)
	if err != nil {
		return nil, err
	}
	if transaction == nil {
		return nil, notFound("Transaction not found")
	}
	tip, err := tipScore(c.view)
	if err != nil {
		return nil, err
	}
	rendered, err := e.renderTransaction(c.view, transaction, tip, options)
	if err != nil {
		return nil, err
	}
	rendered.IsInMempool = &isInMempool
	return &answer{value: rendered, maxAge: 1, fromNode: isInMempool}, nil
}

func (e *Explorer) searchTransactions(c *call) (*answer, error) {
	var search struct {
		TransactionIDs []string `json:"transactionIds"`
	}
	if err := json.NewDecoder(c.Body).Decode(&search); err != nil {
		return nil, badRequest(`The body has to be {"transactionIds": ["..."]}: %s`, err)
	}
	options, err := transactionOptionsOf(c)
	if err != nil {
		return nil, err
	}
	if len(search.TransactionIDs) > maxSearchedTransactions {
		return nil, &apiError{status: http.StatusUnprocessableEntity, message: "Too many transaction ids"}
	}
	if options.resolve != "no" && len(search.TransactionIDs) > maxResolvedTransactions {
		return nil, &apiError{status: http.StatusUnprocessableEntity, message: fmt.Sprintf(
			"Transaction ids count is limited to %d for light and full searches.", maxResolvedTransactions)}
	}
	ids := make([]Hash, 0, len(search.TransactionIDs))
	for _, text := range search.TransactionIDs {
		id, err := ParseHash(strings.ToLower(text))
		if err != nil {
			return nil, badRequest("%q is not a transaction ID", text)
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return e.transactionsAnswer(c, ids, options)
}

// transactionsAnswer returns the transactions that are in the index or in a block, newest first.
func (e *Explorer) transactionsAnswer(c *call, ids []Hash, options *transactionOptions) (*answer, error) {
	tip, err := tipScore(c.view)
	if err != nil {
		return nil, err
	}
	transactions := make([]*Transaction, 0, len(ids))
	for _, id := range ids {
		transaction, err := c.view.Transaction(id)
		if err != nil {
			return nil, err
		}
		if transaction == nil {
			transaction = e.tips.transaction(id)
		}
		if transaction != nil {
			transactions = append(transactions, transaction)
		}
	}
	slices.SortStableFunc(transactions, func(a, b *Transaction) int { return cmp.Compare(b.Time(), a.Time()) })
	rendered := make([]*transactionJSON, len(transactions))
	for i, transaction := range transactions {
		if rendered[i], err = e.renderTransaction(c.view, transaction, tip, options); err != nil {
			return nil, err
		}
	}
	return &answer{value: rendered}, nil
}

// pageCursor writes and reads the "after" parameter, which continues a list where the last page ended.
func pageCursor(blueScore uint64, id Hash) string { return fmt.Sprintf("%d-%s", blueScore, id) }

func pageCursorOf(c *call) (*HistoryCursor, error) {
	text := c.text("after", "")
	if text == "" {
		return nil, nil
	}
	score, id, _ := strings.Cut(text, "-")
	blueScore, err := strconv.ParseUint(score, 10, 64)
	if err != nil {
		return nil, badRequest("after has to be the next value of the page before")
	}
	hash, err := ParseHash(id)
	if err != nil {
		return nil, badRequest("after has to be the next value of the page before")
	}
	return &HistoryCursor{BlueScore: blueScore, TransactionID: hash}, nil
}

type latestTransactionJSON struct {
	TransactionID string `json:"transaction_id"`
	Time          int64  `json:"time"`
	Amount        uint64 `json:"amount"`
	Fee           uint64 `json:"fee"`
	Inputs        int    `json:"inputs"`
	Outputs       int    `json:"outputs"`
	Confirmations uint64 `json:"confirmations"`
	IsCoinbase    bool   `json:"is_coinbase"`
	// SignatureTypes are the kinds of signatures its inputs have, each one once.
	SignatureTypes []string `json:"signature_types,omitempty"`
}

type latestTransactionsJSON struct {
	Transactions []*latestTransactionJSON `json:"transactions"`
	Next         string                   `json:"next"`
}

func (e *Explorer) getLatestTransactions(c *call) (*answer, error) {
	limit, err := c.number("limit", 25, 1, 200)
	if err != nil {
		return nil, err
	}
	after, err := pageCursorOf(c)
	if err != nil {
		return nil, err
	}
	tip, err := tipScore(c.view)
	if err != nil {
		return nil, err
	}
	coinbases, err := c.boolean("coinbases", true)
	if err != nil {
		return nil, err
	}
	list := byte(keyLatest)
	if !coinbases {
		list = keyPayment
	}
	latest, err := c.view.Latest(list, after, int(limit))
	if err != nil {
		return nil, err
	}
	result := &latestTransactionsJSON{Transactions: []*latestTransactionJSON{}}
	for _, entry := range latest {
		transaction, err := c.view.Transaction(entry.TransactionID)
		if err != nil {
			return nil, err
		}
		if transaction == nil || transaction.Acceptance == nil {
			continue
		}
		rendered := &latestTransactionJSON{
			TransactionID: entry.TransactionID.String(), Time: transaction.Acceptance.Time, Fee: transaction.Acceptance.Fee,
			Inputs: len(transaction.Body.Inputs), Outputs: len(transaction.Body.Outputs),
			Confirmations: tip - min(tip, entry.BlueScore) + 1,
			IsCoinbase:    isCoinbase(transaction.Body.DomainTransaction),
		}
		for _, output := range transaction.Body.Outputs {
			rendered.Amount += output.Value
		}
		for i, input := range transaction.Body.Inputs {
			if i >= len(transaction.Acceptance.Inputs) {
				break
			}
			kind, _ := signatureTypeOf(transaction.Acceptance.Inputs[i].Script, input.SignatureScript)
			if kind != "" && !slices.Contains(rendered.SignatureTypes, kind) {
				rendered.SignatureTypes = append(rendered.SignatureTypes, kind)
			}
		}
		result.Transactions = append(result.Transactions, rendered)
	}
	if len(latest) == int(limit) {
		last := latest[len(latest)-1]
		result.Next = pageCursor(last.BlueScore, last.TransactionID)
	}
	return &answer{value: result}, nil
}

type submittedTransactionJSON struct {
	Transaction *struct {
		Version uint16 `json:"version"`
		Inputs  []struct {
			PreviousOutpoint outpointJSON `json:"previousOutpoint"`
			SignatureScript  string       `json:"signatureScript"`
			Sequence         looseNumber  `json:"sequence"`
			SigOpCount       byte         `json:"sigOpCount"`
		} `json:"inputs"`
		Outputs []struct {
			Amount          looseNumber         `json:"amount"`
			ScriptPublicKey scriptPublicKeyJSON `json:"scriptPublicKey"`
		} `json:"outputs"`
		LockTime     looseNumber `json:"lockTime"`
		SubnetworkID string      `json:"subnetworkId"`
		Gas          looseNumber `json:"gas"`
		Payload      string      `json:"payload"`
	} `json:"transaction"`
	AllowOrphan bool `json:"allowOrphan"`
}

// looseNumber is a number or a string with one, as wallets send either.
type looseNumber uint64

func (n *looseNumber) UnmarshalJSON(data []byte) error {
	text := strings.Trim(string(data), `"`)
	if text == "null" || text == "" {
		return nil
	}
	number, err := strconv.ParseUint(text, 10, 64)
	*n = looseNumber(number)
	return errors.WithStack(err)
}

const nativeSubnetworkID = "0000000000000000000000000000000000000000"

func (e *Explorer) submitTransaction(c *call) (*answer, error) {
	var submitted submittedTransactionJSON
	if err := json.NewDecoder(c.Body).Decode(&submitted); err != nil {
		return nil, badRequest("The body is not a transaction: %s", err)
	}
	if submitted.Transaction == nil {
		return nil, badRequest("transaction is missing")
	}
	from := submitted.Transaction
	transaction := &appmessage.RPCTransaction{
		Version: from.Version, LockTime: uint64(from.LockTime), SubnetworkID: from.SubnetworkID,
		Gas: uint64(from.Gas), Payload: from.Payload,
	}
	if transaction.SubnetworkID == "" {
		transaction.SubnetworkID = nativeSubnetworkID
	}
	for _, input := range from.Inputs {
		transaction.Inputs = append(transaction.Inputs, &appmessage.RPCTransactionInput{
			PreviousOutpoint: &appmessage.RPCOutpoint{TransactionID: input.PreviousOutpoint.TransactionID, Index: input.PreviousOutpoint.Index},
			SignatureScript:  input.SignatureScript, Sequence: uint64(input.Sequence), SigOpCount: input.SigOpCount,
		})
	}
	for _, output := range from.Outputs {
		transaction.Outputs = append(transaction.Outputs, &appmessage.RPCTransactionOutput{
			Amount:          uint64(output.Amount),
			ScriptPublicKey: &appmessage.RPCScriptPublicKey{Version: output.ScriptPublicKey.Version, Script: output.ScriptPublicKey.ScriptPublicKey},
		})
	}
	domainTransaction, err := appmessage.RPCTransactionToDomainTransaction(transaction)
	if err != nil {
		return nil, badRequest("The transaction cannot be read: %s", err)
	}
	id := consensushashing.TransactionID(domainTransaction).String()
	response, err := nodeCall(c.Context(), e.node, func(client *rpcclient.RPCClient) (*appmessage.SubmitTransactionResponseMessage, error) {
		return client.SubmitTransaction(transaction, id, submitted.AllowOrphan)
	})
	if err != nil {
		return nil, nodeError(err, http.StatusBadRequest)
	}
	return &answer{value: map[string]string{"transactionId": response.TransactionID}, fromNode: true}, nil
}
