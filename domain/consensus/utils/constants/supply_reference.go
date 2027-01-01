package constants

// ReferenceSupplyTimeUnixMilliseconds is 2026-08-01 00:00:00 UTC, when the balance snapshot that
// utxoforensics -balancecheck compares with was taken on the chain this code was forked from. It is used to
// estimate how many blocks that chain should have produced since, and therefore how much it should have emitted.
const ReferenceSupplyTimeUnixMilliseconds int64 = 1785542400000
