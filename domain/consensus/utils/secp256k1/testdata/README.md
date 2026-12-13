# Test vectors

| File | Source | License |
|---|---|---|
| `bip340_vectors.csv` | `bip-0340/test-vectors.csv` from github.com/bitcoin/bips, line endings changed to LF | BSD-2-Clause, as BIP 340 |
| `wycheproof_ecdsa_secp256k1_sha256_p1363_test.json.gz` | `testvectors_v1/ecdsa_secp256k1_sha256_p1363_test.json` from github.com/C2SP/wycheproof, gzipped | Apache-2.0 |
| `wycheproof_ecdsa_secp256k1_sha256_bitcoin_test.json.gz` | `testvectors_v1/ecdsa_secp256k1_sha256_bitcoin_test.json` from github.com/C2SP/wycheproof, gzipped | Apache-2.0 |

SHA-256 of the files as downloaded (before the line-ending change and gzip):

```
34c9d1d9c3a88d524bc80778540dc43f8306ec249a7485293063c376db851c2d  bip340 test-vectors.csv
7a339efc7134fb2495cd32afdbd692e0f86427d3c24e9073f6a7d858bb8788d2  ecdsa_secp256k1_sha256_p1363_test.json
d3729ce83ff9740c45e74921009a4061eff6c09185b8dd1225ccd06ac57048a4  ecdsa_secp256k1_sha256_bitcoin_test.json
```

`vectors_test.go` reads them. BIP340 rows 15-18 sign messages that are not 32 bytes long; this
package (like the libsecp256k1 version it replaces) signs only 32-byte hashes, so those rows are
skipped. Wycheproof's ECDSA vectors follow plain ECDSA, which accepts a high S; libsecp256k1
rejects it, so the test expects a high-S "valid" vector to fail and its low-S twin (s replaced by
n - s) to pass.
