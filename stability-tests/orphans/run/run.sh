#!/bin/bash
rm -rf /tmp/qdag-temp

QDAG --simnet --appdir=/tmp/qdag-temp --rpclisten 127.0.0.1:44410 --listen 127.0.0.1:44411 --profile=6061 &
QDAG_PID=$!

sleep 1

orphans --simnet --rpcserver 127.0.0.1:44410 -a127.0.0.1:44411 -n20 --profile=7000
TEST_EXIT_CODE=$?

kill $QDAG_PID

wait $QDAG_PID
QDAG_EXIT_CODE=$?

echo "Exit code: $TEST_EXIT_CODE"
echo "QDAG exit code: $QDAG_EXIT_CODE"

if [ $TEST_EXIT_CODE -eq 0 ] && [ $QDAG_EXIT_CODE -eq 0 ]; then
  echo "orphans test: PASSED"
  exit 0
fi
echo "orphans test: FAILED"
exit 1
