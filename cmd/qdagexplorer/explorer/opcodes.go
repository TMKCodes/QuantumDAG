package explorer

import (
	"fmt"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
)

// opcodeMeanings says what each opcode does. x is the item on top of the stack, and a and b are the two on top, b the
// upper one.
var opcodeMeanings = map[byte]string{
	txscript.Op0:                   "Puts an empty item on the stack, which counts as 0 and as false",
	txscript.Op1Negate:             "Puts the number -1 on the stack",
	txscript.OpReserved:            "Fails when it runs",
	txscript.OpNop:                 "Does nothing",
	txscript.OpVer:                 "Fails when it runs",
	txscript.OpIf:                  "Takes x and runs what follows only if x is true",
	txscript.OpNotIf:               "Takes x and runs what follows only if x is false",
	txscript.OpVerIf:               "Fails, also in a branch that is not taken",
	txscript.OpVerNotIf:            "Fails, also in a branch that is not taken",
	txscript.OpElse:                "Runs what follows only if the branch before it was not taken",
	txscript.OpEndIf:               "Ends the branches",
	txscript.OpVerify:              "Takes x and fails unless it is true",
	txscript.OpReturn:              "Fails, so that nobody can ever spend the coins",
	txscript.OpCheckLockTimeVerify: "Takes x and fails if the transaction's lock time is before x",
	txscript.OpCheckSequenceVerify: "Takes x and fails if the coins are to be spent sooner than x after they were accepted",
	txscript.OpToAltStack:          "Moves x to the second stack",
	txscript.OpFromAltStack:        "Moves the top of the second stack back",
	txscript.Op2Drop:               "Removes two items",
	txscript.Op2Dup:                "Copies the two items on top",
	txscript.Op3Dup:                "Copies the three items on top",
	txscript.Op2Over:               "Copies the third and fourth item to the top",
	txscript.Op2Rot:                "Moves the fifth and sixth item to the top",
	txscript.Op2Swap:               "Swaps the two items on top with the two below them",
	txscript.OpIfDup:               "Copies x if it is true",
	txscript.OpDepth:               "Puts the number of items on the stack",
	txscript.OpDrop:                "Removes x",
	txscript.OpDup:                 "Copies x",
	txscript.OpNip:                 "Removes the item below the top",
	txscript.OpOver:                "Copies the item below the top to the top",
	txscript.OpPick:                "Takes x and copies the item that is x below the top",
	txscript.OpRoll:                "Takes x and moves the item that is x below the top to the top",
	txscript.OpRot:                 "Moves the third item to the top",
	txscript.OpSwap:                "Swaps the two items on top",
	txscript.OpTuck:                "Copies x to below the item under it",
	txscript.OpSize:                "Puts the length of x in bytes on the stack, and leaves x",
	txscript.OpEqual:               "Takes a and b and puts whether they are the same",
	txscript.OpEqualVerify:         "Takes a and b and fails unless they are the same",
	txscript.OpReserved1:           "Fails when it runs",
	txscript.OpReserved2:           "Fails when it runs",
	txscript.Op1Add:                "Adds 1 to x",
	txscript.Op1Sub:                "Subtracts 1 from x",
	txscript.OpNegate:              "Changes the sign of x",
	txscript.OpAbs:                 "Makes x positive",
	txscript.OpNot:                 "Turns 0 into 1 and every other number into 0",
	txscript.Op0NotEqual:           "Turns 0 into 0 and every other number into 1",
	txscript.OpAdd:                 "Takes a and b and puts a + b",
	txscript.OpSub:                 "Takes a and b and puts a - b",
	txscript.OpBoolAnd:             "Takes a and b and puts whether neither is 0",
	txscript.OpBoolOr:              "Takes a and b and puts whether one of them is not 0",
	txscript.OpNumEqual:            "Takes a and b and puts whether the numbers are equal",
	txscript.OpNumEqualVerify:      "Takes a and b and fails unless the numbers are equal",
	txscript.OpNumNotEqual:         "Takes a and b and puts whether the numbers differ",
	txscript.OpLessThan:            "Takes a and b and puts whether a < b",
	txscript.OpGreaterThan:         "Takes a and b and puts whether a > b",
	txscript.OpLessThanOrEqual:     "Takes a and b and puts whether a <= b",
	txscript.OpGreaterThanOrEqual:  "Takes a and b and puts whether a >= b",
	txscript.OpMin:                 "Takes a and b and puts the smaller one",
	txscript.OpMax:                 "Takes a and b and puts the larger one",
	txscript.OpWithin:              "Takes a number, a lowest and an end, and puts whether the number is from the lowest up to before the end",
	txscript.OpSHA256:              "Replaces x with its SHA-256 hash",
	txscript.OpBlake2b:             "Replaces x with its BLAKE2b hash",
	txscript.OpCheckSig:            "Takes a signature and a public key and checks the Schnorr signature of this transaction",
	txscript.OpCheckSigVerify:      "Takes a signature and a public key and fails unless the Schnorr signature of this transaction is right",
	txscript.OpCheckSigECDSA:       "Takes a signature and a public key and checks the ECDSA signature of this transaction",
	txscript.OpCheckSigMLDSA44:     "Takes a signature and a public key and checks the ML-DSA-44 signature of this transaction, which quantum computers cannot forge",
	txscript.OpCheckSigMLDSA65:     "Takes a signature and a public key and checks the ML-DSA-65 signature of this transaction, which quantum computers cannot forge",
	txscript.OpCheckSigMLDSA87:     "Takes a signature and a public key and checks the ML-DSA-87 signature of this transaction, which quantum computers cannot forge",
	txscript.OpCheckMultiSig:       "Takes signatures, how many, public keys, and how many, and checks that each Schnorr signature is by another one of the keys",
	txscript.OpCheckMultiSigVerify: "Like OP_CHECKMULTISIG, and fails unless the signatures are right",
	txscript.OpCheckMultiSigECDSA:  "Takes signatures, how many, public keys, and how many, and checks that each ECDSA signature is by another one of the keys",
}

// disabledOpcodes make a script fail even in a branch that is not taken.
var disabledOpcodes = map[byte]bool{
	txscript.OpCat: true, txscript.OpSubStr: true, txscript.OpLeft: true, txscript.OpRight: true, txscript.OpInvert: true,
	txscript.OpAnd: true, txscript.OpOr: true, txscript.OpXor: true, txscript.Op2Mul: true, txscript.Op2Div: true,
	txscript.OpMul: true, txscript.OpDiv: true, txscript.OpMod: true, txscript.OpLShift: true, txscript.OpRShift: true,
}

// transactionOpcodes look at the transaction that spends the coins, so they mean nothing without one.
var transactionOpcodes = map[byte]bool{
	txscript.OpCheckLockTimeVerify: true, txscript.OpCheckSequenceVerify: true,
	txscript.OpCheckSig: true, txscript.OpCheckSigVerify: true, txscript.OpCheckSigECDSA: true, txscript.OpCheckSigMLDSA44: true,
	txscript.OpCheckSigMLDSA65: true, txscript.OpCheckSigMLDSA87: true,
	txscript.OpCheckMultiSig: true, txscript.OpCheckMultiSigVerify: true, txscript.OpCheckMultiSigECDSA: true,
}

func meaningOf(instruction *txscript.Instruction) string {
	switch opcode := instruction.Opcode; {
	case opcode > txscript.Op0 && opcode <= txscript.OpPushData4:
		if len(instruction.Data) == 1 {
			return "Puts 1 byte on the stack"
		}
		return fmt.Sprintf("Puts %d bytes on the stack", len(instruction.Data))
	case opcode >= txscript.Op1 && opcode <= txscript.Op16:
		return fmt.Sprintf("Puts the number %d on the stack", opcode-txscript.Op1+1)
	case disabledOpcodes[opcode]:
		return "Is switched off: a script that has it fails, also in a branch that is not taken"
	case opcodeMeanings[opcode] != "":
		return opcodeMeanings[opcode]
	}
	return "Is not in use, and fails when it runs"
}
