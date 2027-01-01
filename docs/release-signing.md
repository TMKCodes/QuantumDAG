# Release signing

The auto-updater installs an archive only if its checksum is in `SHA512SUMS` and `SHA512SUMS.sig` is a valid
ed25519 signature of that list. The release build (`.github/workflows/deploy.yaml`) makes both. It signs in its last
job, `Sign SHA512SUMS`, which needs the setup below. Until then releases are published unsigned, with a warning in the
build.

Whoever has the private key can run code on every node that installs updates automatically. Keep it only in the
GitHub environment and in an offline backup.

## Setup, once

1. Create the environment `release-signing` **before the next release**, and let only `v*` tags use it. GitHub creates a
   missing environment by itself, without that limit. In Settings → Environments, or with an admin's `gh`:

   ```sh
   gh api -X PUT repos/TMKCodes/QuantumDAG/environments/release-signing \
     -F "deployment_branch_policy[protected_branches]=false" \
     -F "deployment_branch_policy[custom_branch_policies]=true"
   gh api -X POST repos/TMKCodes/QuantumDAG/environments/release-signing/deployment-branch-policies \
     -f "name=v*" -f type=tag
   ```

   It has no required reviewers, so a release is signed without anyone approving it. Anyone who can push a `v*` tag
   and publish a release can therefore get it signed.
2. Make the key on a computer you trust, outside the repository. This needs OpenSSL 3:

   ```sh
   openssl genpkey -algorithm ed25519 -out qdag-release-key.pem
   openssl pkey -in qdag-release-key.pem -pubout -outform DER | tail -c 32 | xxd -p -c 64
   ```

   The second command prints the public key, 64 hex digits.
3. Store the private key in the environment, not as a repository secret, which every workflow can read:

   ```sh
   gh secret set RELEASE_SIGNING_KEY --env release-signing < qdag-release-key.pem
   ```

4. Move `qdag-release-key.pem` to offline storage. GitHub does not show a secret again, and nodes that pin a lost key
   can't update automatically to a release signed with a new one.
5. Set `pinnedReleasePublicKey` in `infrastructure/autoupdate/verify.go` to the public key, commit it, and publish the
   public key where users can compare it. From then on the build fails rather than leave a release unsigned or sign it
   with another key.

Nodes built before step 5 need `--autoupdate-public-key=<public key>`.

## Each release

Publish the release. The build uploads the archives and `SHA512SUMS`, then signs the list and uploads
`SHA512SUMS.sig` by itself. Check that the signature is on the release page. Until it is there, nodes refuse the
release and try again at their next check.

This happens twice: first for Linux and Windows, and again with macOS in the list when its archive is ready. If GitHub
has no macOS machine free, the build ends as failed, but the first list stays valid. Run the failed jobs again to add
macOS.

If the build runs again, its archives and list change, so the signing job has to run again too.

## Checking a signature by hand

With `SHA512SUMS`, `SHA512SUMS.sig` and the public key in the same shell:

```sh
PUBLIC_KEY=<64 hex digits>
printf '302a300506032b6570032100%s' "$PUBLIC_KEY" | xxd -r -p | openssl pkey -pubin -inform DER -out release.pub
openssl pkeyutl -verify -rawin -pubin -inkey release.pub -in SHA512SUMS -sigfile SHA512SUMS.sig
```

## Replacing the key

A build pins one key. Make the new key, pin it in a release that is still signed with the old one, and change the
secret only after that. The build refuses a key that differs from the pinned one, so sign that one release by hand
with `.github/workflows/sign-checksums.sh` and upload `SHA512SUMS.sig`.
