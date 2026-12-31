# qdagwallet compatibility notes

## Default address type

`new-address`, `show-addresses` and `sweep` use ML-DSA-87 (`mldsa87`) unless
`--address-type` names another type. Schnorr and ECDSA addresses need
`--address-type p2pk`, `p2pkh` or `p2sh`, or `--include-all`. A wallet without
ML-DSA-87 keys gets an error, not a weaker address: run
`generate-mldsa87-keys` for a wallet from an older version. An imported wallet
cannot have these keys.

This is the default of the commands only. An RPC request without `addressType`
still means P2PK.

## Coins per payment

A payment has one signature per coin and at most 100,000 grams of mass:

| Signature | Coins with change | Coins without change | In 10-coin mining rewards, with change |
|---|---|---|---|
| Schnorr (`p2pk`) | 88 | 88 | 880 QDAG |
| ECDSA (`p2pk`) | 88 | 88 | 880 QDAG |
| ML-DSA-44 | 20 | 20 | 200 QDAG |
| ML-DSA-65 | 15 | 15 | 150 QDAG |
| ML-DSA-87 (default) | 11 | 12 | 110 QDAG |

These are for single-signature coins sent to the same address type. `p2pkh`,
`p2sh` and multisig coins take more mass, so fewer can fit. A payment that needs
more coins is refused before anything is sent: use `auto-compound` first, and
wait until the new coins are 1,000 blocks old. `TestCoinsPerPayment` checks the
coin counts.

## Listing receive addresses

For a derived single-signature wallet, the daemon's `ShowAddresses` RPC
returns three addresses per used index when `includeAll` is true. The order
is P2PK, P2PKH, then P2SH, and `includeAll` takes precedence over
`addressType`.

Clients that discovered ML-DSA-44 receive addresses through `includeAll`
must list them separately after network activation. Set `includeAll` to
false and request `ADDRESS_TYPE_MLDSA44` (4) for P2PKH or
`ADDRESS_TYPE_MLDSA44_P2SH` (6) for P2SH. ML-DSA-65 has types 7 and 8,
and ML-DSA-87 has 9 and 10, in the same order. The rest of this page
applies to all three levels where it says ML-DSA-44.

New wallets have keys of every level. `generate-mldsa65-keys` and
`generate-mldsa87-keys` add them to an older wallet. Older versions of
`qdagwallet` refuse a keys file that has them.

For a derived multisig wallet, `includeAll` is ignored. Legacy requests
return one P2SH address per used index. After activation, either explicit
ML-DSA-44 type lists the same ML-DSA-44 multisig P2SH addresses.

An activation refusal from `NewAddress` or `ShowAddresses` returns
gRPC status `Unknown` with an activation message. A node application
error can also return `Unknown`, so clients cannot distinguish those
cases using the status code alone.

## Spendable balances and outputs

`GetBalance.pending` includes funds that the wallet cannot currently
spend because of coin maturity or ML-DSA-44 activation. During
pre-activation, the full balance of each tracked ML-DSA-44 address is
pending. `GetUTXOs` continues to list tracked outputs for inspection.

`GetExternalSpendableUTXOs` applies the activation gate to native
ML-DSA-44 addresses and wallet-tracked ML-DSA-44 script hashes. For
an arbitrary external P2SH address, the script hash alone cannot
identify the redeem script. Its outputs are filtered by age and the
existing coinbase rules.

An explicitly chosen payment or compound destination can receive funds
before ML-DSA-44 activation. Those funds become spendable at activation,
subject to the usual maturity rules.
