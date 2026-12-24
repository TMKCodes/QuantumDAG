#!/bin/sh
# Creates a wallet the first time, then keeps it connected to the node on this computer.
cd "$(dirname "$0")" || exit 1
mkdir -p data
if [ ! -f data/wallet.json ]; then
  ./{{.ID}}-wallet create --keys-file=data/wallet.json || exit 1
fi
exec ./{{.ID}}-wallet start-daemon --keys-file=data/wallet.json "$@"
