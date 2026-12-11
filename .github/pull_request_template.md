## What this changes

<!-- The behavior change, in plain words. Link the issue: "Closes #123". -->

## Why

<!-- The cause of the problem, why this fix and not another, and what you deliberately left alone. -->

## How it was tested

<!-- Tests added, commands run, testnet observations. -->

## Checklist

- [ ] `./build_and_test.sh` passes locally
- [ ] Tests cover the changed behavior (long tests call `ci.SkipLongTest`)
- [ ] Commit subjects follow `action(area): message`
- [ ] This PR deals with one issue
- [ ] If this changes behavior that [docs/whitepaper.md](../docs/whitepaper.md) describes (each section names its source files), the paper is updated and Appendix B has a line for it

### Consensus

- [ ] This PR does **not** change consensus rules
- [ ] This PR **does** change consensus rules, and the description explains the split risk and how it was measured
