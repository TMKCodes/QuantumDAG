# gdagminer

QuantumDAGminer is a CPU-based miner for gdag

## Requirements

Go 1.19 or later.

## Installation

#### Build from Source

- Install Go according to the installation instructions here:
  http://golang.org/doc/install

- Ensure Go was installed properly and is a supported version:

```bash
$ go version
```

- Run the following commands to obtain and install gdag including all dependencies:

```bash
$ git clone https://github.com/QuantumDAG/GDAG
$ cd gdag/cmd/gdagminer
$ go install .
```

- Kapaminer should now be installed in `$(go env GOPATH)/bin`. If you did
  not already add the bin directory to your system path during Go installation,
  you are encouraged to do so now.
  
## Usage

The full gdagminer configuration options can be seen with:

```bash
$ gdagminer --help
```

But the minimum configuration needed to run it is:
```bash
$ gdagminer --miningaddr=<YOUR_MINING_ADDRESS>
```