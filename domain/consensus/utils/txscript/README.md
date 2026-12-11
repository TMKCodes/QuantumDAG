txscript
========

[![ISC License](http://img.shields.io/badge/license-ISC-blue.svg)](https://choosealicense.com/licenses/isc/)
[![GoDoc](https://godoc.org/github.com/QuantumDAG/QDAG/txscript?status.png)](http://godoc.org/github.com/QuantumDAG/QDAG/txscript)

Package txscript implements the QuantumDAG transaction script language. There is
a comprehensive test suite.

## QuantumDAG Scripts

QuantumDAG provides a stack-based, FORTH-like language for the scripts in
the quantumdag transactions. This language is not turing complete
although it is still fairly powerful. 

## Examples

* [Standard Pay-to-pubkey Script](http://godoc.org/github.com/QuantumDAG/QDAG/txscript#example-PayToAddrScript)  
  Demonstrates creating a script which pays to a quantumdag address. It also
  prints the created script hex and uses the DisasmString function to display
  the disassembled script.

* [Extracting Details from Standard Scripts](http://godoc.org/github.com/QuantumDAG/QDAG/txscript#example-ExtractPkScriptAddrs)  
  Demonstrates extracting information from a standard public key script.
