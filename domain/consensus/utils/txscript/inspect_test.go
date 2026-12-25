package txscript

import (
	"bytes"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

func TestInstructions(t *testing.T) {
	long := bytes.Repeat([]byte{7}, 300)
	script, err := NewScriptBuilder().AddData([]byte{1, 2, 3}).AddData(long[:100]).AddData(long).AddOp(OpPushData4).AddOp(OpCheckSig).Script()
	if err != nil {
		t.Fatalf("Script: %v", err)
	}
	script = append(script[:len(script)-1], 2, 0, 0, 0, 8, 9, OpCheckSig)
	instructions, err := Instructions(script)
	if err != nil {
		t.Fatalf("Instructions: %v", err)
	}
	want := []Instruction{
		{0, OpData3, "OP_DATA_3", []byte{1, 2, 3}},
		{4, OpPushData1, "OP_PUSHDATA1", long[:100]},
		{106, OpPushData2, "OP_PUSHDATA2", long},
		{409, OpPushData4, "OP_PUSHDATA4", []byte{8, 9}},
		{416, OpCheckSig, "OP_CHECKSIG", nil},
	}
	if len(instructions) != len(want) {
		t.Fatalf("got %d instructions, want %d", len(instructions), len(want))
	}
	for i, got := range instructions {
		if got.Offset != want[i].Offset || got.Opcode != want[i].Opcode || got.Name != want[i].Name || !bytes.Equal(got.Data, want[i].Data) {
			t.Errorf("instruction %d is %+v, want %+v", i, got, want[i])
		}
		if script[got.Offset] != got.Opcode {
			t.Errorf("instruction %d is not at its offset", i)
		}
	}

	instructions, err = Instructions([]byte{OpDup, OpData3, 1})
	if !IsErrorCode(err, ErrMalformedPush) || len(instructions) != 1 || instructions[0].Name != "OP_DUP" {
		t.Errorf("a malformed script gave %+v, %v", instructions, err)
	}
}

func TestNextInstruction(t *testing.T) {
	tx := newMinimalTestTxWith([]byte{Op0}, 0, 0)
	script := &externalapi.ScriptPublicKey{Script: []byte{OpIf, OpDup, OpElse, Op1, OpEndIf}}
	vm, err := NewEngine(script, tx, 0, ScriptNoFlags, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	want := []struct {
		script, instruction int
		isSkipped           bool
	}{{0, 0, false}, {1, 0, false}, {1, 1, true}, {1, 2, false}, {1, 3, false}, {1, 4, false}}
	for i, step := range want {
		index, instruction, isSkipped, err := vm.NextInstruction()
		if err != nil || index != step.script || instruction != step.instruction || isSkipped != step.isSkipped {
			t.Errorf("step %d is at %d:%d, skipped %t, %v; want %+v", i, index, instruction, isSkipped, err, step)
		}
		if done, err := vm.Step(); err != nil || done != (i == len(want)-1) {
			t.Fatalf("Step %d: %t, %v", i, done, err)
		}
	}
	if _, _, _, err := vm.NextInstruction(); !IsErrorCode(err, ErrInvalidProgramCounter) {
		t.Errorf("after the end: %v", err)
	}
}
