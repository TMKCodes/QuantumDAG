#!/bin/bash
rm -rf /tmp/qdag-temp

QDAG --devnet --appdir=/tmp/qdag-temp --rpclisten localhost:44410 --listen localhost:44411 --profile=6061 &
QDAG_PID=$!

sleep 1

infra-level-garbage --devnet -alocalhost:44411 -m messages.dat --profile=7000
TEST_EXIT_CODE=$?

kill $QDAG_PID

wait $QDAG_PID
QDAG_EXIT_CODE=$?

echo "Exit code: $TEST_EXIT_CODE"
echo "QDAG exit code: $QDAG_EXIT_CODE"

if [ $TEST_EXIT_CODE -eq 0 ] && [ $QDAG_EXIT_CODE -eq 0 ]; then
  echo "infra-level-garbage test: PASSED"
  exit 0
fi
echo "infra-level-garbage test: FAILED"
exit 1
