rothschild
==========

A transaction generator for stress-testing a QuantumDAG network. It spends the coins of one address of a
[qdagwallet](../qdagwallet) wallet as fast as a target rate allows, through one or more nodes, and
reports what the nodes accept and refuse. It signs with Schnorr, ECDSA, ML-DSA-44, ML-DSA-65 or ML-DSA-87.

It is a port of [rothschild](https://github.com/HoosatNetwork/rothschild) to this node. The original
does not work against QDAG's mempool and ran into several of its own bugs under load. See
[What changed from the original](#what-changed-from-the-original) below.

## Quick start

```sh
# 1. A wallet just for the run. Add --ecdsa for an ECDSA wallet.
go run ./cmd/qdagwallet create --testnet -f stress-keys.json

# 2. Start rothschild. It spends the wallet's funded address, or prints one to fund.
go run ./cmd/rothschild --testnet -s localhost -f stress-keys.json --tps 20
```

The node must run with `--utxoindex`. The password is prompted for unless you pass `-p`.

Use a wallet only for the run. Rothschild spends the wallet's coins without the qdagwallet daemon
knowing, so a daemon spending from the same address at the same time would build conflicting
transactions.

### Keys and addresses

Rothschild spends one address of the wallet. By default it finds the one to use: it asks the node for
the balances of the wallet's addresses on both key chains, up to 100 indexes past the last used one as
the wallet daemon scans, and spends the address of the run's key types that holds the most coins. It
logs the address it picked, any other funded addresses (send their coins to the picked one to use
them), and any coins on P2PKH or P2SH addresses, which it cannot spend. When no address holds coins it
uses receive index 1, the first address `qdagwallet new-address` hands out, and prints it for you to
fund. `--address-index N` skips the search and spends receive index N.

Without `--key-type`, the search covers both the wallet's own secp256k1 scheme and its ML-DSA
addresses of every level, and the run signs with whichever scheme the chosen address needs. An unfunded wallet, and
`--address-index`, use the wallet's own scheme. `--key-type` restricts the run to one signature scheme,
and so to one of each index's addresses:

| `--key-type` | Address | Notes |
|---|---|---|
| `schnorr` (searched by default in a Schnorr wallet) | P2PK | The address `qdagwallet new-address --address-type p2pk` gives. |
| `ecdsa` (searched by default in an `--ecdsa` wallet) | ECDSA P2PK | |
| `mldsa44` (searched by default) | ML-DSA-44 P2PKH | Any non-imported wallet; derived from the mnemonic like `--address-type mldsa44`. ML-DSA-44 inputs make about 3.7 KB signature scripts, so a payment holds at most 10 inputs before the mempool rate-limits it as compound. |
| `mldsa65` (searched by default) | ML-DSA-65 P2PKH | As `mldsa44`, with 5.3 KB signature scripts and at most 7 inputs. |
| `mldsa87` (searched by default) | ML-DSA-87 P2PKH | As `mldsa44`, with 7.2 KB signature scripts and at most 5 inputs. |

The secp256k1 scheme must be the wallet's own. The same key gives a Schnorr and an ECDSA address,
but qdagwallet only shows the one its file records, so coins on the other would be invisible to it.

A key from `genkeypair`, or any lone private key, enters a wallet with
`qdagwallet import-private-key -f stress-keys.json`. Such an imported wallet, like one imported from the
web wallet, holds Schnorr keys only. For it, `--address-index` picks among its imported keys.

Payments go to `--spend-address` (repeatable). Without it, the run pays its own address, so the
funds circulate and only fees are spent. Multisig wallets are not supported.

## How a run proceeds

1. **The tool waits for coins to age.** A node's mempool refuses any input younger than
   `--input-min-age-daa` DAA score units (1000 by default, about 100 seconds at 10 blocks per
   second). It also refuses any spend of an unconfirmed output. A coin is therefore handed out only
   once virtual has passed its age, plus `--age-margin-daa`.
2. **The tool splits coins.** While the pool holds fewer coins than `--utxo-pool`, it splits each
   coin into `--split-outputs` (default 3) coins of at least `--min-split-value`. A transaction may
   have at most 2 more outputs than inputs before the mempool charges 1 QDAG per extra output, so
   the default split pays only the mass fee. The pool roughly triples every coin lifetime. Splits
   count toward the transaction rate.
3. **The tool pays.** Each transaction sends a random amount, from `--min-output` to `--max-payment`,
   to a random spend address and returns the change.

The default `--utxo-pool` is sized so the target rate never waits for coins: about rate × coin
lifetime × 1.25. The coin lifetime is the input age plus acceptance. At 100 tx/s on a 10 BPS
network that is about 14,000 coins, so fund the key with at least `--utxo-pool × --min-split-value`
sompi (280 QDAG for that example), plus fees. A lower rate needs proportionally less: about
2.8 QDAG per tx/s.

The tool keeps at most `--utxo-limit` coins in memory (by default twice the pool target, and at least
100,000). A run that pays its own address adds a coin to it with every payment, so after a few days the
address can hold millions. The coins over the limit stay on the node, and a refresh loads some of them
when the pool has room. The coin count and value in the statistics cover only the coins held.

Fees are exact: the tool computes the transaction's mass before signing, then charges
`--fee-rate` sompi per gram. The node's relay minimum is 1 sompi per gram. At the minimum, a
1-input payment with change costs about 2,040 sompi with Schnorr or ECDSA, 5,780 with ML-DSA-44, 7,310 with
ML-DSA-65 and 9,270 with ML-DSA-87.

## Stress-testing options

| Flag | Default | Meaning |
|---|---|---|
| `--tps` / `-i` | 1 tx/s | Target rate. `--tps 0` submits as fast as coins and workers allow. |
| `-w`, `--workers` | 4 | Concurrent submitters. Each has its own RPC connection. |
| `-s`, `--rpcserver` | localhost | Repeat it to spread the submissions over several nodes, which tests relay. The first server also provides the UTXO set and the notifications. |
| `--inputs` | 1 | Inputs per transaction: at most 20 (10 for ML-DSA-44, 7 for ML-DSA-65, 5 for ML-DSA-87). From 21 inputs on, or above half the standard mass, the mempool treats a transaction as compound and allows only 10 per address per minute. |
| `--single-output` | off | Send 1-input, 1-output payments with no change. |
| `--split-outputs`, `--utxo-pool`, `--min-split-value` | 3, auto, 0.02 QDAG | Control how the pool grows. |
| `--utxo-limit` | twice `--utxo-pool`, at least 100,000 | Most coins held in memory. It also bounds the rate, to about limit / coin lifetime. A limit below the default pool target lowers the target. `0` loads every coin. |
| `--fee-rate` | 1 | Sompi per gram of mass. Raise it to test fee-rate ordering. |
| `--duration`, `--max-txs` | none | Stop after this long, or after this many transactions. |
| `--input-min-age-daa`, `--age-margin-daa` | 1000, 20 | Match the first to the nodes' `--input-min-age-daa`. Raise the margin when submitting to nodes whose virtual lags the first one. |
| `--pending-timeout` | 11m | Spend a coin again if its transaction is not accepted within this time. The node's mempool expiry is 10 minutes. |
| `--refresh-interval` | 2m | How often to reload the UTXO set, to recover from missed notifications and reorgs. Skipped while the pool holds `--utxo-limit` coins. |

Every `--stats-interval` (10s) the tool logs two lines:
- the submitted and accepted rates, the submit and acceptance latency, refusals by kind, and the
  ticks it could not use: `starved` (no aged coin was ready) and `behind` (every worker was busy);
- the pool: coins ready, maturing and pending, the value held, and fees paid.

| Refusal kind | Meaning |
|---|---|
| `immature` | A node's virtual is behind the first server's. Raise `--age-margin-daa`. |
| `spent` | The coin was already spent, by this tool's own earlier submission whose reply was lost. |
| `missing` | The coin was reorged away. |
| `fee` | The flags build transactions the node refuses. |

## What changed from the original

- **Network and keys:** `--testnet`, `--devnet` and `--simnet` select the network; the original was
  hard-wired to mainnet. Keys come from a qdagwallet keys file instead of a JSON file with a raw
  private key, and may be Schnorr, ECDSA or ML-DSA of any level; the original signed with Schnorr only. The run
  refuses a node that is on another network.
- **Coin age:** the original spent a coin 10 DAA units after its acceptance. Every QDAG node refuses
  that.
- **Double spends:** after a successful submission the original put the spent coins back and spent
  them again on the next tick. It then ignored the node's double-spend refusal. A coin now stays
  pending until the node reports it spent, and change is learned from UTXOsChanged notifications.
  The original learned of change only when it ran out of coins entirely.
- **Fee:** the original paid a fixed 100,000 sompi per transaction, about 30 times the relay minimum
  for a 1-input transaction, and could build transactions that would be charged as compound.
- **Rate:** the original sent one transaction per tick from one goroutine, with up to 10 inputs. It
  exited if a tick took over a minute, and panicked on any refusal it did not recognize. Submissions
  now run concurrently, each on its own RPC connection: a shared connection discards the replies
  of concurrent submissions. Every refusal is classified and counted, and the run keeps going.
