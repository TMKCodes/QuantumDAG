// Copyright (c) 2013-2017 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package txscript

import (
	"fmt"
	"math"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
)

// ScriptFlags is a bitmask defining additional operations or tests that will be
// done when executing a script pair.
type ScriptFlags uint32

const (
	// ScriptNoFlags is used when you want to use ScriptFlags without raising any flags
	ScriptNoFlags ScriptFlags = 0

	// ScriptEnableDisabledOpcodes makes some historically-disabled opcodes
	// executable by the script engine.
	//
	// NOTE: This flag is intentionally opt-in so that consensus validation can
	// keep using ScriptNoFlags and preserve the current behavior.
	ScriptEnableDisabledOpcodes ScriptFlags = 1 << 0

	// ScriptEnableMLDSA44 activates OP_CHECKSIGMLDSA44 and lets its public key and
	// signature pushes exceed MaxScriptElementSize (see isMLDSAElementSize).
	// Without it, opcode 0xa6 fails as an unknown opcode exactly as it always has.
	//
	// Consensus sets it for every transaction; see transactionValidator.scriptFlagsForDAAScore.
	ScriptEnableMLDSA44 ScriptFlags = 1 << 1

	// ScriptEnableMLDSA65 is ScriptEnableMLDSA44 for OP_CHECKSIGMLDSA65 (0xa7).
	ScriptEnableMLDSA65 ScriptFlags = 1 << 2

	// ScriptEnableMLDSA87 is ScriptEnableMLDSA44 for OP_CHECKSIGMLDSA87 (0xb2).
	ScriptEnableMLDSA87 ScriptFlags = 1 << 3

	// ScriptEnableMLDSA enables every ML-DSA opcode. These are the flags of consensus.
	ScriptEnableMLDSA = ScriptEnableMLDSA44 | ScriptEnableMLDSA65 | ScriptEnableMLDSA87
)

// mldsaFlag returns the flag that enables the opcode of level.
func mldsaFlag(level mldsa.Level) ScriptFlags {
	return ScriptEnableMLDSA44 << level
}

const (
	// MaxStackSize is the maximum combined height of stack and alt stack
	// during execution.
	MaxStackSize = 244

	// MaxScriptSize is the maximum allowed length of a raw script. Signature scripts have a limit of
	// their own under the ML-DSA flags, MaxSignatureScriptSize.
	MaxScriptSize = 10000

	// MaxSignatureScriptSize is the maximum allowed length of a signature script when any ML-DSA flag
	// is set. It holds a multisig spend with every signature of MaxMLDSAMultiSigKeys keys at the
	// largest level, ML-DSA-87 (79,985 bytes). Public key scripts keep MaxScriptSize, so the UTXO set
	// admits nothing larger than before; what a signature script costs is bounded by its mass.
	MaxSignatureScriptSize = 80000
)

// Engine is the virtual machine that executes scripts.
type Engine struct {
	scriptVersion       uint16
	scripts             [][]parsedOpcode
	scriptIdx           int
	scriptOff           int
	dstack              stack // data stack
	astack              stack // alt stack
	tx                  externalapi.DomainTransaction
	txIdx               int
	condStack           []int
	numOps              int
	flags               ScriptFlags
	sigCache            *SigCache
	sigCacheECDSA       *SigCacheECDSA
	mldsaCache          *MLDSACache
	sigHashReusedValues *consensushashing.SighashReusedValues
	isP2SH              bool     // treat execution as pay-to-script-hash
	savedFirstStack     [][]byte // stack from first script for p2sh scripts
}

// Reset clears the Engine state for reuse, preserving slice capacities.
func (vm *Engine) Reset() {
	clear(vm.scripts)
	vm.scripts = vm.scripts[:0]
	vm.scriptIdx = 0
	vm.scriptOff = 0
	clear(vm.dstack.stk)
	vm.dstack.stk = vm.dstack.stk[:0]
	clear(vm.astack.stk)
	vm.astack.stk = vm.astack.stk[:0]
	clear(vm.condStack)
	vm.condStack = vm.condStack[:0]
	vm.numOps = 0
	vm.isP2SH = false
	vm.tx = externalapi.DomainTransaction{}
	vm.txIdx = 0
	vm.sigCache = nil
	vm.sigCacheECDSA = nil
	vm.mldsaCache = nil
	vm.sigHashReusedValues = nil
	clear(vm.savedFirstStack)
	vm.savedFirstStack = vm.savedFirstStack[:0]
}

// isBranchExecuting returns whether or not the current conditional branch is
// actively executing. For example, when the data stack has an OP_FALSE on it
// and an OP_IF is encountered, the branch is inactive until an OP_ELSE or
// OP_ENDIF is encountered. It properly handles nested conditionals.
func (vm *Engine) isBranchExecuting() bool {
	n := len(vm.condStack)
	if n == 0 {
		return true
	}
	return vm.condStack[n-1] == OpCondTrue
}

// executeOpcode performs execution on the passed opcode. It takes into account
// whether or not it is hidden by conditionals, but some rules still must be
// tested in this case.
func (vm *Engine) executeOpcode(pop *parsedOpcode) error {
	allowDisabled := vm.flags&ScriptEnableDisabledOpcodes != 0

	// Disabled opcodes fail on program counter unless explicitly enabled.
	if pop.isDisabled() && !allowDisabled {
		str := fmt.Sprintf("attempt to execute disabled opcode %s",
			pop.opcode.name)
		return scriptError(ErrDisabledOpcode, str)
	}

	// Always-illegal opcodes fail on program counter.
	if pop.alwaysIllegal() {
		str := fmt.Sprintf("attempt to execute reserved opcode %s",
			pop.opcode.name)
		return scriptError(ErrReservedOpcode, str)
	}

	// Note that this includes OP_RESERVED which counts as a push operation.
	if pop.opcode.value > Op16 {
		vm.numOps++
		if vm.numOps > MaxOpsPerScript {
			str := fmt.Sprintf("exceeded max operation limit of %d",
				MaxOpsPerScript)
			return scriptError(ErrTooManyOperations, str)
		}
	} else if len(pop.data) > MaxScriptElementSize &&
		!isMLDSAElementSize(len(pop.data), vm.flags) {
		str := fmt.Sprintf("element size %d exceeds max allowed size %d",
			len(pop.data), MaxScriptElementSize)
		return scriptError(ErrElementTooBig, str)
	}

	isExecuting := vm.isBranchExecuting()

	// Nothing left to do when this is not a conditional opcode and it is
	// not in an executing branch.
	if !isExecuting && !pop.isConditional() {
		return nil
	}

	// Ensure all executed data push opcodes use the minimal encoding when
	// executing an active branch.
	if isExecuting && pop.opcode.value != 0 && pop.opcode.value <= OpPushData4 {
		if err := pop.checkMinimalDataPush(); err != nil {
			return err
		}
	}

	return pop.opcode.opfunc(pop, vm)
}

// disasm is a helper function to produce the output for DisasmPC and
// DisasmScript. It produces the opcode prefixed by the program counter at the
// provided position in the script. It does no error checking and leaves that
// to the caller to provide a valid offset.
func (vm *Engine) disasm(scriptIdx int, scriptOff int) string {
	return fmt.Sprintf("%02x:%04x: %s", scriptIdx, scriptOff,
		vm.scripts[scriptIdx][scriptOff].print(false))
}

// validPC returns an error if the current script position is valid for
// execution, nil otherwise.
func (vm *Engine) validPC() error {
	if vm.scriptIdx >= len(vm.scripts) {
		str := fmt.Sprintf("past input scripts %d:%d %d:xxxx",
			vm.scriptIdx, vm.scriptOff, len(vm.scripts))
		return scriptError(ErrInvalidProgramCounter, str)
	}
	if vm.scriptOff >= len(vm.scripts[vm.scriptIdx]) {
		str := fmt.Sprintf("past input scripts %d:%d %d:%04d",
			vm.scriptIdx, vm.scriptOff, vm.scriptIdx,
			len(vm.scripts[vm.scriptIdx]))
		return scriptError(ErrInvalidProgramCounter, str)
	}
	return nil
}

// curPC returns either the current script and offset, or an error if the
// position isn't valid.
func (vm *Engine) curPC() (script int, off int, err error) {
	err = vm.validPC()
	if err != nil {
		return 0, 0, err
	}
	return vm.scriptIdx, vm.scriptOff, nil
}

// DisasmPC returns the string for the disassembly of the opcode that will be
// next to execute when Step() is called.
func (vm *Engine) DisasmPC() (string, error) {
	scriptIdx, scriptOff, err := vm.curPC()
	if err != nil {
		return "", err
	}
	return vm.disasm(scriptIdx, scriptOff), nil
}

// DisasmScript returns the disassembly string for the script at the requested
// offset index. Index 0 is the signature script and 1 is the public key
// script.
func (vm *Engine) DisasmScript(idx int) (string, error) {
	if idx < 0 {
		str := fmt.Sprintf("script index %d < 0", idx)
		return "", scriptError(ErrInvalidIndex, str)
	}
	if idx >= len(vm.scripts) {
		str := fmt.Sprintf("script index %d >= total scripts %d", idx,
			len(vm.scripts))
		return "", scriptError(ErrInvalidIndex, str)
	}

	var disstr string
	for i := range vm.scripts[idx] {
		disstr = disstr + vm.disasm(idx, i) + "\n"
	}
	return disstr, nil
}

// CheckErrorCondition returns nil if the running script has ended and was
// successful, leaving a true boolean on the stack. An error otherwise,
// including if the script has not finished.
func (vm *Engine) CheckErrorCondition(finalScript bool) error {
	// Check execution is actually done. When pc is past the end of script
	// array there are no more scripts to run.
	if vm.scriptIdx < len(vm.scripts) {
		return scriptError(ErrScriptUnfinished,
			"error check when script unfinished")
	}

	if finalScript {
		depth := vm.dstack.Depth()
		if depth > 1 {
			str := fmt.Sprintf("stack contains %d unexpected items", depth-1)
			return scriptError(ErrCleanStack, str)
		} else if depth < 1 {
			return scriptError(ErrEmptyStack,
				"stack empty at end of script execution")
		}
	}

	v, err := vm.dstack.PopBool()
	if err != nil {
		return err
	}
	if !v {
		// Log interesting data.
		log.Tracef("%s", logger.NewLogClosure(func() string {
			dis0, _ := vm.DisasmScript(0)
			dis1, _ := vm.DisasmScript(1)
			return fmt.Sprintf("scripts failed: script0: %s\n"+
				"script1: %s", dis0, dis1)
		}))
		return scriptError(ErrEvalFalse,
			"false stack entry at end of script execution")
	}
	return nil
}

// Step will execute the next instruction and move the program counter to the
// next opcode in the script, or the next script if the current has ended. Step
// will return true in the case that the last opcode was successfully executed.
//
// The result of calling Step or any other method is undefined if an error is
// returned.
func (vm *Engine) Step() (done bool, err error) {
	// Verify that it is pointing to a valid script address.
	err = vm.validPC()
	if err != nil {
		return true, err
	}
	opcode := &vm.scripts[vm.scriptIdx][vm.scriptOff]
	vm.scriptOff++

	// Execute the opcode while taking into account several things such as
	// disabled opcodes, illegal opcodes, maximum allowed operations per
	// script, maximum script element sizes, and conditionals.
	err = vm.executeOpcode(opcode)
	if err != nil {
		return true, err
	}

	// The number of elements in the combination of the data and alt stacks
	// must not exceed the maximum number of stack elements allowed.
	combinedStackSize := vm.dstack.Depth() + vm.astack.Depth()
	if combinedStackSize > MaxStackSize {
		str := fmt.Sprintf("combined stack size %d > max allowed %d",
			combinedStackSize, MaxStackSize)
		return false, scriptError(ErrStackOverflow, str)
	}

	// Prepare for next instruction.
	if vm.scriptOff >= len(vm.scripts[vm.scriptIdx]) {
		// Illegal to have an `if' that straddles two scripts.
		if len(vm.condStack) != 0 {
			return false, scriptError(ErrUnbalancedConditional,
				"end of script reached in conditional execution")
		}

		// Alt stack doesn't persist.
		if altDepth := vm.astack.Depth(); altDepth > 0 {
			_ = vm.astack.DropN(altDepth)
		}

		vm.numOps = 0 // number of ops is per script.
		vm.scriptOff = 0
		switch {
		case vm.scriptIdx == 0 && vm.isP2SH:
			vm.scriptIdx++
			vm.savedFirstStack = vm.GetStack()
		case vm.scriptIdx == 1 && vm.isP2SH:
			// Put us past the end for CheckErrorCondition()
			vm.scriptIdx++
			// Check script ran successfully and pull the script
			// out of the first stack and execute that.
			if err := vm.CheckErrorCondition(false); err != nil {
				return false, err
			}

			script := vm.savedFirstStack[len(vm.savedFirstStack)-1]
			pops, err := ParseScript(script)
			if err != nil {
				return false, err
			}
			vm.scripts = append(vm.scripts, pops)

			// Set stack to be the stack from first script minus the
			// script itself.
			vm.SetStack(vm.savedFirstStack[:len(vm.savedFirstStack)-1])
		default:
			vm.scriptIdx++
		}
		// There are zero length scripts in the wild.
		if vm.scriptIdx < len(vm.scripts) && vm.scriptOff >= len(vm.scripts[vm.scriptIdx]) {
			vm.scriptIdx++
		}
		if vm.scriptIdx >= len(vm.scripts) {
			return true, nil
		}
	}
	return false, nil
}

// Execute will execute all scripts in the script engine and return either nil
// for successful validation or an error if one occurred.
func (vm *Engine) Execute() (err error) {
	if vm.scriptVersion > constants.MaxScriptPublicKeyVersion {
		str := fmt.Sprintf("unsupported script public key version %d (max: %d)",
			vm.scriptVersion, constants.MaxScriptPublicKeyVersion)
		return scriptError(ErrUnsupportedScriptVersion, str)
	}
	done := false
	for !done {
		log.Tracef("%s", logger.NewLogClosure(func() string {
			dis, err := vm.DisasmPC()
			if err != nil {
				return fmt.Sprintf("stepping (%s)", err)
			}
			return fmt.Sprintf("stepping %s", dis)
		}))

		done, err = vm.Step()
		if err != nil {
			return err
		}
		log.Tracef("%s", logger.NewLogClosure(func() string {
			var dstr, astr string

			// If we're tracing, dump the stacks.
			if vm.dstack.Depth() != 0 {
				dstr = "Stack:\n" + vm.dstack.String()
			}
			if vm.astack.Depth() != 0 {
				astr = "AltStack:\n" + vm.astack.String()
			}

			return dstr + astr
		}))
	}

	return vm.CheckErrorCondition(true)
}

// checkPubKeyEncoding returns whether or not the passed public key adheres to
// the strict encoding requirements if enabled.
func (vm *Engine) checkPubKeyEncoding(pubKey []byte) error {
	if len(pubKey) == 32 {
		return nil
	}

	return scriptError(ErrPubKeyFormat, "unsupported public key type")
}

func (vm *Engine) checkPubKeyEncodingECDSA(pubKey []byte) error {
	if len(pubKey) == 33 {
		return nil
	}

	return scriptError(ErrPubKeyFormat, "unsupported public key type")
}

// checkSignatureLength returns whether or not the passed signature is
// in the correct Schnorr format.
func (vm *Engine) checkSignatureLength(sig []byte) error {
	if len(sig) != 64 {
		message := fmt.Sprintf("invalid signature length %d", len(sig))
		return scriptError(ErrSigLength, message)
	}
	return nil
}

func (vm *Engine) checkSignatureLengthECDSA(sig []byte) error {
	if len(sig) != 64 {
		message := fmt.Sprintf("invalid signature length %d", len(sig))
		return scriptError(ErrSigLength, message)
	}
	return nil
}

// isMLDSAElementSize reports whether a push of size bytes is one of the elements that flags exempt
// from MaxScriptElementSize: a public key of an enabled ML-DSA level, or a signature of one with its
// trailing sighash type byte.
//
// The exemption is by exact size rather than a raised limit so that enabling a level
// admits these two elements and nothing else: every other push stays capped
// at MaxScriptElementSize.
func isMLDSAElementSize(size int, flags ScriptFlags) bool {
	for _, level := range mldsa.Levels {
		if flags&mldsaFlag(level) != 0 && (size == level.PublicKeySize() || size == level.SignatureSize()+1) {
			return true
		}
	}
	return false
}

// getStack returns the contents of stack as a byte array bottom up
func getStack(stack *stack) [][]byte {
	depth := stack.Depth()
	if depth == 0 {
		return nil
	}
	array := make([][]byte, depth)
	for i := range array {
		if i > math.MaxInt32 {
			panic("stack depth exceeds int32")
		}
		//nolint:gosec // bounded by the explicit MaxInt32 check above
		stackIndex := int32(i)
		// PeekByteArray can't fail due to overflow, already checked
		array[len(array)-i-1], _ = stack.PeekByteArray(stackIndex)
	}
	return array
}

// setStack sets the stack to the contents of the array where the last item in
// the array is the top item in the stack.
func setStack(stack *stack, data [][]byte) {
	if depth := stack.Depth(); depth > 0 {
		_ = stack.DropN(depth)
	}

	for i := range data {
		stack.PushByteArray(data[i])
	}
}

// GetStack returns the contents of the primary stack as an array, where the
// last item in the array is the top of the stack.
func (vm *Engine) GetStack() [][]byte {
	return getStack(&vm.dstack)
}

// SetStack sets the contents of the primary stack to the contents of the
// provided array where the last item in the array will be the top of the stack.
func (vm *Engine) SetStack(data [][]byte) {
	setStack(&vm.dstack, data)
}

// GetAltStack returns the contents of the alternate stack as an array where the
// last item in the array is the top of the stack.
func (vm *Engine) GetAltStack() [][]byte {
	return getStack(&vm.astack)
}

// SetAltStack sets the contents of the alternate stack to the contents of the
// provided array where the last item in the array will be the top of the stack.
func (vm *Engine) SetAltStack(data [][]byte) {
	setStack(&vm.astack, data)
}

// NewEngine returns a new script engine for the provided public key script,
// transaction, and input index. The flags modify the behavior of the script
// engine according to the description provided by each flag.
func NewEngine(scriptPubKey *externalapi.ScriptPublicKey, tx *externalapi.DomainTransaction, txIdx int, flags ScriptFlags,
	sigCache *SigCache, sigCacheECDSA *SigCacheECDSA, mldsaCache *MLDSACache,
	sighashReusedValues *consensushashing.SighashReusedValues,
) (*Engine, error) {
	vm := &Engine{}
	err := vm.Init(scriptPubKey, tx, txIdx, flags, sigCache, sigCacheECDSA, mldsaCache, sighashReusedValues)
	if err != nil {
		return nil, err
	}
	return vm, nil
}

// Init initializes the Engine with the provided parameters.
func (vm *Engine) Init(scriptPubKey *externalapi.ScriptPublicKey, tx *externalapi.DomainTransaction, txIdx int, flags ScriptFlags,
	sigCache *SigCache, sigCacheECDSA *SigCacheECDSA, mldsaCache *MLDSACache,
	sighashReusedValues *consensushashing.SighashReusedValues,
) error {
	// The provided transaction input index must refer to a valid input.
	if txIdx < 0 || txIdx >= len(tx.Inputs) {
		str := fmt.Sprintf("transaction input index %d is negative or "+
			">= %d", txIdx, len(tx.Inputs))
		return scriptError(ErrInvalidIndex, str)
	}
	scriptSig := tx.Inputs[txIdx].SignatureScript

	// When both the signature script and public key script are empty the
	// result is necessarily an error since the stack would end up being
	// empty which is equivalent to a false top element. Thus, just return
	// the relevant error now as an optimization.
	if len(scriptSig) == 0 && len(scriptPubKey.Script) == 0 {
		return scriptError(ErrEvalFalse,
			"false stack entry at end of script execution")
	}
	vm.scriptVersion = scriptPubKey.Version
	vm.flags = flags
	vm.sigCache = sigCache
	vm.sigCacheECDSA = sigCacheECDSA
	vm.mldsaCache = mldsaCache

	if vm.scriptVersion > constants.MaxScriptPublicKeyVersion {
		str := fmt.Sprintf("unsupported script public key version %d (max: %d)",
			vm.scriptVersion, constants.MaxScriptPublicKeyVersion)
		return scriptError(ErrUnsupportedScriptVersion, str)
	}
	maxSignatureScriptSize := MaxScriptSize
	if flags&ScriptEnableMLDSA != 0 {
		maxSignatureScriptSize = MaxSignatureScriptSize
	}
	parsedScriptSig, err := parseScriptAndVerifySize(scriptSig, maxSignatureScriptSize)
	if err != nil {
		return err
	}
	// The signature script must only contain data pushes
	if !isPushOnly(parsedScriptSig) {
		return scriptError(ErrNotPushOnly,
			"signature script is not push only")
	}

	parsedScriptPubKey, err := parseScriptAndVerifySize(scriptPubKey.Script, MaxScriptSize)
	if err != nil {
		return err
	}

	// Reuse backing capacity for the script slice when possible.
	if cap(vm.scripts) >= 2 {
		vm.scripts = vm.scripts[:2]
	} else {
		vm.scripts = make([][]parsedOpcode, 2)
	}
	vm.scripts[0] = parsedScriptSig
	vm.scripts[1] = parsedScriptPubKey

	// Advance the program counter to the public key script if the signature
	// script is empty since there is nothing to execute for it in that
	// case.
	if len(scriptSig) == 0 {
		vm.scriptIdx++
	}

	if isScriptHash(vm.scripts[1]) {
		// Only accept input scripts that push data for P2SH.
		if !isPushOnly(vm.scripts[0]) {
			return scriptError(ErrNotPushOnly,
				"pay to script hash is not push only")
		}
		vm.isP2SH = true
	}

	vm.tx = *tx
	vm.txIdx = txIdx
	vm.sigHashReusedValues = sighashReusedValues

	return nil
}

func parseScriptAndVerifySize(script []byte, maxSize int) ([]parsedOpcode, error) {
	if len(script) > maxSize {
		str := fmt.Sprintf("script size %d is larger than max "+
			"allowed size %d", len(script), maxSize)
		return nil, scriptError(ErrScriptTooBig, str)
	}
	return ParseScript(script)
}
