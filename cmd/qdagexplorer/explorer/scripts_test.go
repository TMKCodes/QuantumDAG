package explorer

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"golang.org/x/crypto/blake2b"
)

func newTestExplorer(t *testing.T) *Explorer {
	t.Helper()
	e, err := New(&Config{Params: &dagconfig.SimnetParams, NodeAddress: "127.0.0.1:1"})
	if err != nil {
		t.Fatalf("New: %+v", err)
	}
	t.Cleanup(func() { _ = e.Stop() })
	return e
}

func request(t *testing.T, e *Explorer, method, path, body string, into any) int {
	t.Helper()
	recorder := httptest.NewRecorder()
	e.Handler().ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
	if err := json.Unmarshal(recorder.Body.Bytes(), into); err != nil {
		t.Fatalf("%s %s: %s in %s", method, path, err, recorder.Body)
	}
	return recorder.Code
}

// TestEmission compares the plan with the table in section 9.2 of the whitepaper.
func TestEmission(t *testing.T) {
	var plan []emissionJSON
	request(t, newTestExplorer(t), "GET", "/info/emission", "", &plan)
	if len(plan) != emissionYears {
		t.Fatalf("%d years, want %d", len(plan), emissionYears)
	}
	const coin = 100_000_000
	launch := float64(360 * 278_400)
	for year, want := range map[int]struct{ reward, supply float64 }{1: {10, 3.16e9}, 2: {8.165, 5.73e9}, 5: {4.444, 10.96e9}, 20: {0.212, 16.90e9}} {
		entry := plan[year-1]
		if reward := float64(entry.BlockReward) / coin; math.Abs(reward-want.reward) > 0.001 {
			t.Errorf("year %d pays %f, want %f", year, reward, want.reward)
		}
		if supply := float64(entry.Supply)/coin - launch; math.Abs(supply-want.supply) > 0.01e9 {
			t.Errorf("year %d ends with %f coins, want %f", year, supply, want.supply)
		}
	}
}

func analyze(t *testing.T, e *Explorer, output, signature []byte) *scriptAnalysisJSON {
	t.Helper()
	analysis := &scriptAnalysisJSON{}
	body := fmt.Sprintf(`{"scriptPublicKey": "%x", "signatureScript": "%x"}`, output, signature)
	if status := request(t, e, "POST", "/scripts/analyze", body, analysis); status != http.StatusOK {
		t.Fatalf("status %d for %s", status, body)
	}
	return analysis
}

// stacks follows the steps the way a reader does.
func stacks(t *testing.T, analysis *scriptAnalysisJSON) (all [][]string) {
	t.Helper()
	var stack []string
	for i, step := range analysis.Steps {
		if step.Kept > len(stack) {
			t.Fatalf("step %d keeps %d of %d items", i, step.Kept, len(stack))
		}
		stack = append(slices.Clone(stack[:step.Kept]), step.Pushed...)
		all = append(all, stack)
	}
	return all
}

func requireResult(t *testing.T, analysis *scriptAnalysisJSON, status, code string) {
	t.Helper()
	if analysis.Result.Status != status || analysis.Result.Code != code {
		t.Fatalf("the result is %+v, want %s %s", analysis.Result, status, code)
	}
}

func TestAnalyzeScript(t *testing.T) {
	e := newTestExplorer(t)

	analysis := analyze(t, e, []byte{txscript.OpAdd, txscript.Op5, txscript.OpEqual}, []byte{txscript.Op2, txscript.Op3})
	requireResult(t, analysis, scriptValid, "")
	want := [][]string{{"02"}, {"02", "03"}, {"05"}, {"05", "05"}, {"01"}}
	if got := stacks(t, analysis); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the stacks are %v, want %v", got, want)
	}

	// The branch that is not taken is told as such
	branches := []byte{txscript.OpIf, txscript.Op7, txscript.OpElse, txscript.Op1, txscript.OpEndIf}
	analysis = analyze(t, e, branches, []byte{txscript.Op0})
	requireResult(t, analysis, scriptValid, "")
	for i, step := range analysis.Steps {
		if step.IsSkipped != (i == 2) {
			t.Errorf("step %d is skipped: %t", i, step.IsSkipped)
		}
	}

	// The second stack
	analysis = analyze(t, e, []byte{txscript.OpToAltStack, txscript.OpFromAltStack}, []byte{txscript.Op1})
	requireResult(t, analysis, scriptValid, "")
	if step := analysis.Steps[1]; len(step.AltPushed) != 1 || step.AltPushed[0] != "01" || step.Kept != 0 {
		t.Errorf("OP_TOALTSTACK gave %+v", step)
	}

	requireResult(t, analyze(t, e, []byte{txscript.Op1, txscript.Op1}, nil), scriptInvalid, "ErrCleanStack")
	requireResult(t, analyze(t, e, []byte{txscript.OpReturn}, []byte{txscript.Op1}), scriptInvalid, "ErrEarlyReturn")
	requireResult(t, analyze(t, e, []byte{txscript.OpTrue}, []byte{txscript.OpDup}), scriptInvalid, "ErrNotPushOnly")
	requireResult(t, analyze(t, e, []byte{txscript.OpEqual}, []byte{txscript.Op1}), scriptInvalid, "ErrInvalidStackOperation")
	analysis = analyze(t, e, []byte{txscript.OpDup, txscript.OpData3, 1}, nil)
	requireResult(t, analysis, scriptInvalid, "ErrMalformedPush")
	if script := analysis.Scripts[1]; len(script.Instructions) != 1 || script.Problem == "" {
		t.Errorf("a malformed script is told as %+v", script)
	}

	// Without a transaction there is nothing to say about its signature, wherever that is checked
	key := append([]byte{txscript.OpData32}, bytes.Repeat([]byte{7}, 32)...)
	analysis = analyze(t, e, append(key, txscript.OpCheckSig), []byte{txscript.Op1})
	requireResult(t, analysis, scriptUnknown, "")
	if analysis.Scripts[1].Type != "pubkey" || analysis.Scripts[1].Address == "" || len(analysis.Steps) != 2 {
		t.Errorf("a payment to a public key is told as %+v", analysis)
	}
	requireResult(t, analyze(t, e, []byte{txscript.Op0, txscript.OpIf, txscript.OpCheckSig, txscript.OpEndIf, txscript.Op1}, nil), scriptValid, "")
}

// An output script alone is a condition that nobody has met yet, not a mistake.
func TestAnalyzeOutputAlone(t *testing.T) {
	e := newTestExplorer(t)
	key := strings.Repeat("07", 32)
	for script, class := range map[string]string{
		"76aa202ba045a3f636fd538b13896b2e3cfc638bd197f8f65f0fd342cbd1e880f7c3f088a6": "pubkeyhashmldsa44",
		"20" + key + "ac":   "pubkey",
		"aa20" + key + "87": "scripthash",
		"935587":            "nonstandard",
	} {
		output, err := hex.DecodeString(script)
		if err != nil {
			t.Fatal(err)
		}
		analysis := analyze(t, e, output, nil)
		requireResult(t, analysis, scriptOutput, "")
		if analysis.Scripts[1].Type != class || len(analysis.Steps) != 0 || analysis.Result.Message == "" {
			t.Errorf("%s alone is told as %+v with the output %+v", class, analysis, analysis.Scripts[1])
		}
	}
	// One that needs nothing from a spender runs
	requireResult(t, analyze(t, e, []byte{txscript.OpTrue}, nil), scriptValid, "")
}

func TestAnalyzeScriptHash(t *testing.T) {
	e := newTestExplorer(t)
	for _, redeem := range [][]byte{{txscript.Op2, txscript.OpEqual}, {txscript.OpData3, 1}} {
		output, err := txscript.PayToScriptHashScript(redeem)
		if err != nil {
			t.Fatalf("PayToScriptHashScript: %+v", err)
		}
		signature := append([]byte{txscript.Op2, byte(len(redeem))}, redeem...)
		analysis := analyze(t, e, output, signature)
		if len(analysis.Scripts) != 3 || analysis.Scripts[2].Role != "redeem" || analysis.Scripts[2].Hex != hex.EncodeToString(redeem) {
			t.Fatalf("the script behind the hash is missing from %+v", analysis.Scripts)
		}
		if redeem[0] != txscript.Op2 {
			requireResult(t, analysis, scriptInvalid, "ErrMalformedPush")
			continue
		}
		requireResult(t, analysis, scriptValid, "")
		all := stacks(t, analysis)
		// After the hash was compared, the script and the result are gone
		if last := analysis.Steps[len(all)-3]; last.Script != 1 || fmt.Sprint(all[len(all)-3]) != "[02]" {
			t.Errorf("before the script behind the hash the stack is %v at %+v", all[len(all)-3], last)
		}

		wrong := analyze(t, e, output, []byte{txscript.Op2, 1, txscript.Op1})
		requireResult(t, wrong, scriptInvalid, "ErrEvalFalse")
	}
}

func TestAnalyzeLimits(t *testing.T) {
	e := newTestExplorer(t)

	// An empty item below 100 of 520 bytes, and then the lowest one goes to the top again and again
	script := append([]byte{txscript.Op0, txscript.OpPushData2, 8, 2}, bytes.Repeat([]byte{7}, 520)...)
	script = append(script, bytes.Repeat([]byte{txscript.OpDup}, 99)...)
	script = append(script, bytes.Repeat([]byte{txscript.OpData1, 100, txscript.OpRoll}, 100)...)
	analysis := analyze(t, e, script, nil)
	requireResult(t, analysis, scriptInvalid, "ErrCleanStack")
	if !analysis.IsShortened {
		t.Error("a run with much on the stack is told whole")
	}
	told := 0
	for _, step := range analysis.Steps {
		for _, item := range step.Pushed {
			told += len(item) / 2
		}
	}
	if told > maxToldBytes {
		t.Errorf("%d bytes were told", told)
	}
	stacks(t, analysis)

	many := bytes.Repeat([]byte{txscript.Op1, txscript.OpDrop}, 100)
	pushes := append([]byte{txscript.Op0, txscript.OpIf}, bytes.Repeat([]byte{txscript.Op1}, 3000)...)
	pushes = append(append(pushes, txscript.OpEndIf), txscript.Op1)
	if analysis = analyze(t, e, append(many, txscript.Op1), nil); analysis.IsShortened || len(analysis.Steps) != 201 {
		t.Errorf("%d steps were told", len(analysis.Steps))
	}
	analysis = analyze(t, e, pushes, nil)
	requireResult(t, analysis, scriptValid, "")
	if !analysis.IsShortened || len(analysis.Steps) != maxToldSteps {
		t.Errorf("%d of 3004 steps were told, shortened %t", len(analysis.Steps), analysis.IsShortened)
	}

	for _, body := range []string{
		`{}`, `[]`, `{"scriptPublicKey": "5"}`, `{"signatureScript": "xy"}`, `{"scriptPublicKey": "` + strings.Repeat("51", 10_001) + `"}`,
	} {
		var problem map[string]string
		if status := request(t, e, "POST", "/scripts/analyze", body, &problem); status != http.StatusBadRequest || problem["detail"] == "" {
			t.Errorf("%.40s gave %d %v", body, status, problem)
		}
	}
	unsupported := &scriptAnalysisJSON{}
	request(t, e, "POST", "/scripts/analyze", `{"scriptPublicKey": "51", "version": 9}`, unsupported)
	requireResult(t, unsupported, scriptInvalid, "ErrUnsupportedScriptVersion")
}

// TestOpcodeMeanings requires that what is said to fail does, and nothing else.
func TestOpcodeMeanings(t *testing.T) {
	e := newTestExplorer(t)
	for code := range 256 {
		opcode := byte(code)
		if opcode > txscript.Op0 && opcode <= txscript.OpPushData4 {
			continue
		}
		analysis := analyze(t, e, []byte{txscript.Op1, txscript.Op1, txscript.Op1, txscript.Op1, txscript.Op1, txscript.Op1, opcode}, nil)
		instruction := analysis.Scripts[1].Instructions[6]
		saysItFails := strings.HasPrefix(instruction.Meaning, "Fails") || strings.HasPrefix(instruction.Meaning, "Is ")
		result := analysis.Result
		fails := slices.Contains([]string{"ErrReservedOpcode", "ErrDisabledOpcode", "ErrEarlyReturn"}, result.Code)
		if fails != saysItFails {
			t.Errorf("%s: %q, but the engine says %+v", instruction.Opcode, instruction.Meaning, result)
		}
	}
}

// TestInputScript runs a real ML-DSA payment of each level, from the index and without what it needs.
func TestInputScript(t *testing.T) {
	for level, opcode := range map[mldsa.Level]byte{
		mldsa.Level44: txscript.OpCheckSigMLDSA44, mldsa.Level65: txscript.OpCheckSigMLDSA65, mldsa.Level87: txscript.OpCheckSigMLDSA87,
	} {
		t.Run(level.String(), func(t *testing.T) { testInputScript(t, level, opcode) })
	}
}

func testInputScript(t *testing.T, level mldsa.Level, opcode byte) {
	e := newTestExplorer(t)
	publicKey, privateKey, err := mldsa.NewKeyFromSeed(level, &[mldsa.SeedSize]byte{1})
	if err != nil {
		t.Fatalf("NewKeyFromSeed: %+v", err)
	}
	ordinary, _ := testCoins(t)
	source := spend(ordinary, 1)
	keyHash := blake2b.Sum256(publicKey.Bytes())
	source.Outputs[0] = &externalapi.DomainTransactionOutput{Value: 9, ScriptPublicKey: &externalapi.ScriptPublicKey{Script: slices.Concat(
		[]byte{txscript.OpDup, txscript.OpBlake2b, txscript.OpData32}, keyHash[:], []byte{txscript.OpEqualVerify, opcode})}}
	payment := spend(ordinary[:1], 2)
	payment.Inputs[0].PreviousOutpoint = externalapi.DomainOutpoint{TransactionID: *consensushashing.TransactionID(source)}
	payment.Inputs[0].UTXOEntry = utxo.NewUTXOEntry(9, source.Outputs[0].ScriptPublicKey, false, 0)
	payment.ID = nil
	payment.Inputs[0].SignatureScript, err = txscript.SignatureScriptMLDSA(payment, 0, consensushashing.SigHashAll, privateKey, &consensushashing.SighashReusedValues{})
	if err != nil {
		t.Fatalf("SignatureScriptMLDSA: %+v", err)
	}

	store := func(transactions ...*externalapi.DomainTransaction) {
		w := newWriter(e.store, &State{}, nil)
		for _, transaction := range transactions {
			if err := w.storeUnaccepted(txIDOf(consensushashing.TransactionID(transaction)), transaction); err != nil {
				t.Fatalf("storeUnaccepted: %+v", err)
			}
		}
		if _, err := w.commit(); err != nil {
			t.Fatalf("commit: %+v", err)
		}
	}
	path := "/transactions/" + consensushashing.TransactionID(payment).String() + "/inputs/"

	store(payment)
	analysis := &scriptAnalysisJSON{}
	request(t, e, "GET", path+"0/script", "", analysis)
	requireResult(t, analysis, scriptUnknown, "")
	if len(analysis.Scripts) != 1 || analysis.Input.Coin != nil {
		t.Errorf("without the coin the answer is %+v", analysis)
	}

	store(source)
	analysis = &scriptAnalysisJSON{}
	request(t, e, "GET", path+"0/script", "", analysis)
	requireResult(t, analysis, scriptValid, "")
	if input := analysis.Input; input.Coin.Amount != 9 || input.CountedSigOps == nil || *input.CountedSigOps != 1 || input.SigOpCount != 1 {
		t.Errorf("the input is told as %+v", input)
	}
	if len(analysis.Steps) != 7 {
		t.Errorf("%d steps, want 7", len(analysis.Steps))
	}

	told := &transactionJSON{}
	request(t, e, "GET", "/transactions/"+consensushashing.TransactionID(payment).String()+"?resolve_previous_outpoints=light", "", told)
	if len(told.Inputs) != 1 || told.Inputs[0].SignatureType != level.String() {
		t.Errorf("the transaction does not say that its signature is %s: %+v", level, told.Inputs)
	}

	var problem map[string]string
	for index, want := range map[string]int{"1": 404, "x": 400, "-1": 400} {
		if status := request(t, e, "GET", path+index+"/script", "", &problem); status != want {
			t.Errorf("input %s gave %d, want %d", index, status, want)
		}
	}
}
