#!/bin/bash
rm -rf /tmp/gdag-temp

GDAG --simnet --appdir=/tmp/gdag-temp --rpclisten 127.0.0.1:42420 --listen 127.0.0.1:42421 --profile=6061 &
GDAG_PID=$!

sleep 1

orphans --simnet --rpcserver 127.0.0.1:42420 -a127.0.0.1:42421 -n20 --profile=7000
TEST_EXIT_CODE=$?

kill $GDAG_PID

wait $GDAG_PID
GDAG_EXIT_CODE=$?

echo "Exit code: $TEST_EXIT_CODE"
echo "GDAG exit code: $GDAG_EXIT_CODE"

if [ $TEST_EXIT_CODE -eq 0 ] && [ $GDAG_EXIT_CODE -eq 0 ]; then
  echo "orphans test: PASSED"
  exit 0
fi
echo "orphans test: FAILED"
exit 1
