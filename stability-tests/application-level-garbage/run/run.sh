#!/bin/bash
rm -rf /tmp/gdag-temp

GDAG --devnet --appdir=/tmp/gdag-temp --profile=6061 --loglevel=debug &
GDAG_PID=$!
GDAG_KILLED=0
function killGDAGIfNotKilled() {
    if [ $GDAG_KILLED -eq 0 ]; then
      kill $GDAG_PID
    fi
}
trap "killGDAGIfNotKilled" EXIT

sleep 1

application-level-garbage --devnet -alocalhost:44411 -b blocks.dat --profile=7000
TEST_EXIT_CODE=$?

kill $GDAG_PID

wait $GDAG_PID
GDAG_KILLED=1
GDAG_EXIT_CODE=$?

echo "Exit code: $TEST_EXIT_CODE"
echo "GDAG exit code: $GDAG_EXIT_CODE"

if [ $TEST_EXIT_CODE -eq 0 ] && [ $GDAG_EXIT_CODE -eq 0 ]; then
  echo "application-level-garbage test: PASSED"
  exit 0
fi
echo "application-level-garbage test: FAILED"
exit 1
