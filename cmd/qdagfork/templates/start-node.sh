#!/bin/sh
# Starts a node that joins the running network.
cd "$(dirname "$0")" || exit 1
exec ./{{.ID}}-node --appdir=data --configfile=data/node.conf --utxoindex "$@"
