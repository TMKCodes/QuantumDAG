#!/bin/bash
rm -rf /tmp/gdag-temp

GDAG --devnet --appdir=/tmp/gdag-temp --profile=6061 --loglevel=debug &
GDAG_PID=$!

sleep 1

rpc-stability --devnet -p commands.json --profile=7000
TEST_EXIT_CODE=$?

kill $GDAG_PID

wait $GDAG_PID
GDAG_EXIT_CODE=$?

echo "Exit code: $TEST_EXIT_CODE"
echo "GDAG exit code: $GDAG_EXIT_CODE"

if [ $TEST_EXIT_CODE -eq 0 ] && [ $GDAG_EXIT_CODE -eq 0 ]; then
  echo "rpc-stability test: PASSED"
  exit 0
fi
echo "rpc-stability test: FAILED"
exit 1
