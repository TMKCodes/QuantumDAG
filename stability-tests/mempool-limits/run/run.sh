#!/bin/bash

APPDIR=/tmp/gdag-temp
GDAG_RPC_PORT=29587

rm -rf "${APPDIR}"

GDAG --simnet --appdir="${APPDIR}" --rpclisten=0.0.0.0:"${GDAG_RPC_PORT}" --profile=6061 &
GDAG_PID=$!

sleep 1

RUN_STABILITY_TESTS=true go test ../ -v -timeout 86400s -- --rpc-address=127.0.0.1:"${GDAG_RPC_PORT}" --profile=7000
TEST_EXIT_CODE=$?

kill $GDAG_PID

wait $GDAG_PID
GDAG_EXIT_CODE=$?

echo "Exit code: $TEST_EXIT_CODE"
echo "GDAG exit code: $GDAG_EXIT_CODE"

if [ $TEST_EXIT_CODE -eq 0 ] && [ $GDAG_EXIT_CODE -eq 0 ]; then
  echo "mempool-limits test: PASSED"
  exit 0
fi
echo "mempool-limits test: FAILED"
exit 1
