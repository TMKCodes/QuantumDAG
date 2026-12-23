#!/bin/sh
# Starts the very first node of the network, which may mine before it has any peers.
cd "$(dirname "$0")" || exit 1
exec ./{{.ID}}-node --appdir=data --configfile=data/node.conf --utxoindex --allow-submit-block-when-not-synced "$@"
