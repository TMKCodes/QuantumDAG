package txscript

// Instruction is one opcode of a script with its data, for programs that show scripts to people.
type Instruction struct {
	// Offset is where in the script it starts.
	Offset int
	Opcode byte
	Name   string
	// Data is what the opcode pushes, nil for one that carries no data.
	Data []byte
}

// Instructions takes a script apart. When the script is malformed it returns what comes before the mistake too.
func Instructions(script []byte) ([]Instruction, error) {
	pops, err := ParseScript(script)
	instructions := make([]Instruction, len(pops))
	offset := 0
	for i := range pops {
		op := pops[i].opcode
		instructions[i] = Instruction{Offset: offset, Opcode: op.value, Name: op.name, Data: pops[i].data}
		if op.length > 0 {
			offset += op.length
		} else {
			// The opcode, the length of the data, and the data
			offset += 1 - op.length + len(pops[i].data)
		}
	}
	return instructions, err
}

// NextInstruction returns which instruction of which script the next call of Step runs. isSkipped is whether it is in a
// branch that is not taken. The scripts are those of DisasmScript. It returns an error when nothing is left to run.
func (vm *Engine) NextInstruction() (script, instruction int, isSkipped bool, err error) {
	script, instruction, err = vm.curPC()
	if err != nil {
		return 0, 0, false, err
	}
	isSkipped = !vm.isBranchExecuting() && !vm.scripts[script][instruction].isConditional()
	return script, instruction, isSkipped, nil
}
