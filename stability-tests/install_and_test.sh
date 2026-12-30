#!/bin/sh -ex

FLAGS=$@

export PATH="$(go env GOPATH)/bin:$PATH"

# Formatting, staticcheck and the unit tests are build_and_test.sh's job.
go install $FLAGS ../...

if [ -n "${SLOW}" ]
then
  ./run/run.sh slow
else
  ./run/run.sh
fi
