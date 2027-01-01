# Test vectors

| File | Source | License |
|---|---|---|
| `wycheproof_mldsa_44_verify_test.json.gz` | `testvectors_v1/mldsa_44_verify_test.json` from github.com/C2SP/wycheproof, gzipped | Apache-2.0 |
| `wycheproof_mldsa_65_verify_test.json.gz` | `testvectors_v1/mldsa_65_verify_test.json` from github.com/C2SP/wycheproof, gzipped | Apache-2.0 |
| `wycheproof_mldsa_87_verify_test.json.gz` | `testvectors_v1/mldsa_87_verify_test.json` from github.com/C2SP/wycheproof, gzipped | Apache-2.0 |

They are from Wycheproof commit `cb2308fa39a7451e03405ef4796d62dc9924d82d`. SHA-256 of the files as
downloaded (before gzip):

```
f70759c95146ff3057ae9708438f6e8d25ba822e3af11d2e87bb20d9a9c39d0e  mldsa_44_verify_test.json
1ca235f61928421a173a171780beb00264ae9155dc33c52a11e1766cc7979034  mldsa_65_verify_test.json
54adffe10f6dad7941ffd97f77ad4e5c85cb3a54d44cf5ce1c95cb1757b9ba14  mldsa_87_verify_test.json
```

`wycheproof_test.go` reads them. QDAG verifies with an empty context string only, so the test expects
every vector with another context to fail, the ones Wycheproof calls valid too.

Passing these vectors is evidence that QDAG implements FIPS 204 verification correctly. It is not a
FIPS validation or a NIST certification, and must not be described as one.
