# Security policy

QuantumDAG is research software. Even so, a vulnerability in the node can cost
testnet participants their setup and, on mainnet, their funds, so please report it
privately.

## Reporting a vulnerability

**Don't open a public issue.** Use GitHub's private vulnerability reporting instead:

👉 [Report a vulnerability](https://github.com/TMKCodes/QuantumDAG/security/advisories/new)

Include:

- the affected component (`qdag`, `qdagwallet`, `qdagminer`, `qdagctl` or a library package)
- the version (`qdag --version`)
- steps to reproduce, or a proof of concept
- the impact you expect: consensus split, crash, fund loss, key exposure, denial of service

The maintainers will acknowledge the report, keep you informed while it is fixed, and
credit you in the advisory unless you would rather stay anonymous.

## Scope

Reports are especially welcome for:

- consensus bugs that could split the network or allow invalid blocks or transactions
- flaws in the ML-DSA-44 script opcodes or the wallet's key handling
- remote crashes or resource exhaustion over P2P

The RPC interface has no authentication and is meant to stay on localhost. Exposing it
publicly is a configuration problem, not a vulnerability.

## Supported versions

Only the latest release and `master` receive security fixes.
