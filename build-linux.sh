#!/bin/sh
set -eu
cd "$(dirname "$0")"
go build -o gdag .
./gdag --version || true
