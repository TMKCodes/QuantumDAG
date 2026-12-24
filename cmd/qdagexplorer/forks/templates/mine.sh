#!/bin/sh
# Mines with this computer's processor to the address you enter.
cd "$(dirname "$0")" || exit 1
address="$1"
if [ -z "$address" ]; then
  printf 'Address to mine to ({{.AddressPrefix}}:...): '
  read -r address
fi
exec ./{{.ID}}-miner --mine-when-not-synced --miningaddr="$address"
