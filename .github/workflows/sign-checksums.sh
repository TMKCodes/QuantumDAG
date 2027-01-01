#!/usr/bin/env bash
# Signs a checksum list with the release key, for infrastructure/autoupdate/verify.go.
#
#   RELEASE_SIGNING_KEY="$(cat key.pem)" sign-checksums.sh <list> <pinned public key, hex, may be empty>
#
# Writes <list>.sig, the raw 64-byte ed25519 signature of the list. Without a signing key it writes nothing,
# and fails only when a key is pinned: nodes that pin a key refuse a release without a signature.
set -euo pipefail

list=$1
pinned=$(printf '%s' "${2-}" | tr 'A-F' 'a-f')

if [ -z "${RELEASE_SIGNING_KEY-}" ]; then
  if [ -n "$pinned" ]; then
    echo "::error::A release key is pinned in verify.go, but the RELEASE_SIGNING_KEY secret is not set."
    exit 1
  fi
  echo "::warning::RELEASE_SIGNING_KEY is not set, so this release is not signed and nodes cannot update to it."
  exit 0
fi

umask 077
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
printf '%s\n' "$RELEASE_SIGNING_KEY" > "$work/key.pem"
unset RELEASE_SIGNING_KEY

# An ed25519 public key in DER is this fixed 12-byte prefix and the 32 bytes of the key.
openssl pkey -in "$work/key.pem" -pubout -out "$work/public.pem"
der=$(openssl pkey -pubin -in "$work/public.pem" -outform DER | od -An -v -tx1 | tr -d ' \n')
public=${der#302a300506032b6570032100}
if [ "$public" = "$der" ] || [ ${#public} -ne 64 ]; then
  echo "::error::RELEASE_SIGNING_KEY is not an ed25519 private key."
  exit 1
fi

if [ -z "$pinned" ]; then
  echo "::warning::No release key is pinned in verify.go. Nodes need --autoupdate-public-key=$public"
elif [ "$public" != "$pinned" ]; then
  echo "::error::RELEASE_SIGNING_KEY belongs to $public, but verify.go pins $pinned."
  exit 1
fi

openssl pkeyutl -sign -rawin -inkey "$work/key.pem" -in "$list" -out "$work/signature"
openssl pkeyutl -verify -rawin -pubin -inkey "$work/public.pem" -in "$list" -sigfile "$work/signature"
cat "$work/signature" > "$list.sig"
echo "Signed $list with the release key $public"
