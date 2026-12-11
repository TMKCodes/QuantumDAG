#!/bin/bash

APPDIR=/tmp/qdag-temp
QDAG_RPC_PORT=29587

rm -rf "${APPDIR}"

QDAG --simnet --appdir="${APPDIR}" --rpclisten=0.0.0.0:"${QDAG_RPC_PORT}" --profile=6061 &
QDAG_PID=$!

sleep 1

RUN_STABILITY_TESTS=true go test ../ -v -timeout 86400s -- --rpc-address=127.0.0.1:"${QDAG_RPC_PORT}" --profile=7000
TEST_EXIT_CODE=$?

kill $QDAG_PID

wait $QDAG_PID
QDAG_EXIT_CODE=$?

echo "Exit code: $TEST_EXIT_CODE"
echo "QDAG exit code: $QDAG_EXIT_CODE"

if [ $TEST_EXIT_CODE -eq 0 ] && [ $QDAG_EXIT_CODE -eq 0 ]; then
  echo "mempool-limits test: PASSED"
  exit 0
fi
echo "mempool-limits test: FAILED"
exit 1
