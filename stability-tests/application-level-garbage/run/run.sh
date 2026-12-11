#!/bin/bash
rm -rf /tmp/qdag-temp

QDAG --devnet --appdir=/tmp/qdag-temp --profile=6061 --loglevel=debug &
QDAG_PID=$!
QDAG_KILLED=0
function killQDAGIfNotKilled() {
    if [ $QDAG_KILLED -eq 0 ]; then
      kill $QDAG_PID
    fi
}
trap "killQDAGIfNotKilled" EXIT

sleep 1

application-level-garbage --devnet -alocalhost:44411 -b blocks.dat --profile=7000
TEST_EXIT_CODE=$?

kill $QDAG_PID

wait $QDAG_PID
QDAG_KILLED=1
QDAG_EXIT_CODE=$?

echo "Exit code: $TEST_EXIT_CODE"
echo "QDAG exit code: $QDAG_EXIT_CODE"

if [ $TEST_EXIT_CODE -eq 0 ] && [ $QDAG_EXIT_CODE -eq 0 ]; then
  echo "application-level-garbage test: PASSED"
  exit 0
fi
echo "application-level-garbage test: FAILED"
exit 1
