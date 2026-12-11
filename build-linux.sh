#!/bin/sh
set -eu
cd "$(dirname "$0")"
go build -o qdag .
./qdag --version || true
