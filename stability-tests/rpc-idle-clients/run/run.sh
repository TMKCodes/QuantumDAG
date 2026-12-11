#!/bin/bash
rm -rf /tmp/qdag-temp

NUM_CLIENTS=128
QDAG --devnet --appdir=/tmp/qdag-temp --profile=6061 --rpcmaxwebsockets=$NUM_CLIENTS &
QDAG_PID=$!
QDAG_KILLED=0
function killQDAGIfNotKilled() {
  if [ $QDAG_KILLED -eq 0 ]; then
    kill $QDAG_PID
  fi
}
trap "killQDAGIfNotKilled" EXIT

sleep 1

rpc-idle-clients --devnet --profile=7000 -n=$NUM_CLIENTS
TEST_EXIT_CODE=$?

kill $QDAG_PID

wait $QDAG_PID
QDAG_EXIT_CODE=$?
QDAG_KILLED=1

echo "Exit code: $TEST_EXIT_CODE"
echo "QDAG exit code: $QDAG_EXIT_CODE"

if [ $TEST_EXIT_CODE -eq 0 ] && [ $QDAG_EXIT_CODE -eq 0 ]; then
  echo "rpc-idle-clients test: PASSED"
  exit 0
fi
echo "rpc-idle-clients test: FAILED"
exit 1
