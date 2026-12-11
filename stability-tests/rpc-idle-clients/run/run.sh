#!/bin/bash
rm -rf /tmp/gdag-temp

NUM_CLIENTS=128
GDAG --devnet --appdir=/tmp/gdag-temp --profile=6061 --rpcmaxwebsockets=$NUM_CLIENTS &
GDAG_PID=$!
GDAG_KILLED=0
function killGDAGIfNotKilled() {
  if [ $GDAG_KILLED -eq 0 ]; then
    kill $GDAG_PID
  fi
}
trap "killGDAGIfNotKilled" EXIT

sleep 1

rpc-idle-clients --devnet --profile=7000 -n=$NUM_CLIENTS
TEST_EXIT_CODE=$?

kill $GDAG_PID

wait $GDAG_PID
GDAG_EXIT_CODE=$?
GDAG_KILLED=1

echo "Exit code: $TEST_EXIT_CODE"
echo "GDAG exit code: $GDAG_EXIT_CODE"

if [ $TEST_EXIT_CODE -eq 0 ] && [ $GDAG_EXIT_CODE -eq 0 ]; then
  echo "rpc-idle-clients test: PASSED"
  exit 0
fi
echo "rpc-idle-clients test: FAILED"
exit 1
