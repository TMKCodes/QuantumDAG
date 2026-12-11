#!/bin/bash
rm -rf /tmp/gdag-temp

GDAG --devnet --appdir=/tmp/gdag-temp --rpclisten localhost:42420 --listen localhost:42421 --profile=6061 &
GDAG_PID=$!

sleep 1

infra-level-garbage --devnet -alocalhost:42421 -m messages.dat --profile=7000
TEST_EXIT_CODE=$?

kill $GDAG_PID

wait $GDAG_PID
GDAG_EXIT_CODE=$?

echo "Exit code: $TEST_EXIT_CODE"
echo "GDAG exit code: $GDAG_EXIT_CODE"

if [ $TEST_EXIT_CODE -eq 0 ] && [ $GDAG_EXIT_CODE -eq 0 ]; then
  echo "infra-level-garbage test: PASSED"
  exit 0
fi
echo "infra-level-garbage test: FAILED"
exit 1
