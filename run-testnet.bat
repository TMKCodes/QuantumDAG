@echo off
setlocal EnableDelayedExpansion

REM ============================================================================
REM QDAG Testnet Launcher for Windows
REM Launches 2 nodes, 2 miners, and rothschild to spam transactions
REM Used to reproduce mempool propagation issue
REM ============================================================================

set PROJECT_ROOT=%~dp0
set NETWORK=--simnet
set NODE1_RPC=127.0.0.1:14410
set NODE1_P2P=127.0.0.1:14411
set NODE2_RPC=127.0.0.1:14412
set NODE2_P2P=127.0.0.1:14413
set NODE1_DIR=%PROJECT_ROOT%\testnet\node1
set NODE2_DIR=%PROJECT_ROOT%\testnet\node2
set WALLET_DIR=%PROJECT_ROOT%\testnet\wallet
set LOG_DIR=%PROJECT_ROOT%\testnet\logs
set BIN_DIR=%PROJECT_ROOT%\testnet\bin

REM Add bin directory to PATH so qdagctl can be found
set PATH=%BIN_DIR%;%PATH%

echo ================================================================================
echo QDAG Testnet Launcher
echo ================================================================================
echo Project Root: %PROJECT_ROOT%
echo Network: simnet
echo Node 1 RPC: %NODE1_RPC%  P2P: %NODE1_P2P%
echo Node 2 RPC: %NODE2_RPC%  P2P: %NODE2_P2P%
echo.

where go >nul 2>&1
if errorlevel 1 (
    echo ERROR: Go is not installed or not in PATH.
    exit /b 1
)

echo [1/6] Creating directories...
if not exist "%NODE1_DIR%" mkdir "%NODE1_DIR%"
if not exist "%NODE2_DIR%" mkdir "%NODE2_DIR%"
if not exist "%WALLET_DIR%" mkdir "%WALLET_DIR%"
if not exist "%LOG_DIR%" mkdir "%LOG_DIR%"
if not exist "%BIN_DIR%" mkdir "%BIN_DIR%"
echo   Directories created.

echo.
echo [2/6] Building binaries...
cd /d "%PROJECT_ROOT%"

echo   Building qdag...
go build -tags=ci -o "%BIN_DIR%\qdag.exe" .
if errorlevel 1 (echo ERROR: Failed to build qdag & exit /b 1)

echo   Building qdagminer...
go build -tags=ci -o "%BIN_DIR%\qdagminer.exe" ./cmd/qdagminer
if errorlevel 1 (echo ERROR: Failed to build qdagminer & exit /b 1)

echo   Building rothschild...
go build -tags=ci -o "%BIN_DIR%\rothschild.exe" ./cmd/rothschild
if errorlevel 1 (echo ERROR: Failed to build rothschild & exit /b 1)

echo   Building genkeypair...
go build -tags=ci -o "%BIN_DIR%\genkeypair.exe" ./cmd/genkeypair
if errorlevel 1 (echo ERROR: Failed to build genkeypair & exit /b 1)

echo   Building qdagwallet...
go build -tags=ci -o "%BIN_DIR%\qdagwallet.exe" ./cmd/qdagwallet
if errorlevel 1 (echo ERROR: Failed to build qdagwallet & exit /b 1)

echo   Building qdagctl...
go build -tags=ci -o "%BIN_DIR%\qdagctl.exe" ./cmd/qdagctl
if errorlevel 1 (echo ERROR: Failed to build qdagctl & exit /b 1)

echo   All binaries built.

echo.
echo [3/6] Generating mining addresses...
"%BIN_DIR%\genkeypair.exe" %NETWORK% > "%WALLET_DIR%\miner1_address.txt"
if errorlevel 1 (echo ERROR: Failed to generate miner1 address & exit /b 1)

"%BIN_DIR%\genkeypair.exe" %NETWORK% > "%WALLET_DIR%\miner2_address.txt"
if errorlevel 1 (echo ERROR: Failed to generate miner2 address & exit /b 1)

for /f "tokens=2*" %%a in ("%WALLET_DIR%\miner1_address.txt") do set MINER1_ADDR=%%a
for /f "tokens=2*" %%a in ("%WALLET_DIR%\miner2_address.txt") do set MINER2_ADDR=%%a

echo   Miner 1 address: %MINER1_ADDR%
echo   Miner 2 address: %MINER2_ADDR%

echo.
echo [4/6] Creating wallet for rothschild...
cd /d "%PROJECT_ROOT%"
"%BIN_DIR%\qdagwallet.exe" create %NETWORK% -f "%WALLET_DIR%\rothschild-keys.json" -p ""
if errorlevel 1 (echo ERROR: Failed to create rothschild wallet & exit /b 1)
echo   Wallet created (empty password).

echo.
echo [5/6] Starting Node 1 (non-mining)...
cd /d "%PROJECT_ROOT%"
start "QDAG-Node1" /D "%NODE1_DIR%" "%BIN_DIR%\qdag.exe" %NETWORK% --appdir="%NODE1_DIR%" --logdir="%LOG_DIR%" --rpclisten="%NODE1_RPC%" --listen="%NODE1_P2P%" --utxoindex --loglevel=info
echo   Node 1 starting (RPC: %NODE1_RPC%, P2P: %NODE1_P2P%)

echo   Starting Node 2 (connected to Node 1)...
start "QDAG-Node2" /D "%NODE2_DIR%" "%BIN_DIR%\qdag.exe" %NETWORK% --appdir="%NODE2_DIR%" --logdir="%LOG_DIR%" --rpclisten="%NODE2_RPC%" --listen="%NODE2_P2P%" --connect="%NODE1_P2P%" --utxoindex --loglevel=info
echo   Node 2 starting (RPC: %NODE2_RPC%, P2P: %NODE2_P2P%, peer: Node 1)

echo.
echo   Waiting for nodes to initialize (10 seconds)...
timeout /t 10 /nobreak >nul

echo.
echo [6/6] Starting miners...
echo   Starting Miner 1 (mining on Node 1)...
start "QDAG-Miner1" /D "%NODE1_DIR%" "%BIN_DIR%\qdagminer.exe" --rpcserver="%NODE1_RPC%" --miningaddr="%MINER1_ADDR%" --mine-when-not-synced --loglevel=info
echo   Miner 1 started.

echo   Starting Miner 2 (mining on Node 2)...
start "QDAG-Miner2" /D "%NODE2_DIR%" "%BIN_DIR%\qdagminer.exe" --rpcserver="%NODE2_RPC%" --miningaddr="%MINER2_ADDR%" --mine-when-not-synced --loglevel=info
echo   Miner 2 started.

echo.
echo   Waiting for miners to connect (5 seconds)...
timeout /t 5 /nobreak >nul

echo   Starting rothschild transaction spammer...
echo   Rothschild submits transactions to Node 1 (%NODE1_RPC%)
start "QDAG-Rothschild" /D "%WALLET_DIR%" "%BIN_DIR%\rothschild.exe" %NETWORK% -s "%NODE1_RPC%" -f "%WALLET_DIR%\rothschild-keys.json" -p "" --tps 10 --workers 4 --inputs 1 --split-outputs 3 --fee-rate 1 --loglevel=info
echo   Rothschild started (10 tx/s to Node 1).

echo.
echo ================================================================================
echo TESTNET IS RUNNING
echo ================================================================================
echo.
echo Processes started:
echo   QDAG-Node1    - Node 1 (RPC: %NODE1_RPC%, P2P: %NODE1_P2P%)
echo   QDAG-Node2    - Node 2 (RPC: %NODE2_RPC%, P2P: %NODE2_P2P%, peer: Node 1)
echo   QDAG-Miner1   - Miner 1 (mining on Node 1, addr: %MINER1_ADDR%)
echo   QDAG-Miner2   - Miner 2 (mining on Node 2, addr: %MINER2_ADDR%)
echo   QDAG-Rothschild - Transaction spammer (10 tx/s to Node 1)
echo.
echo Logs: %LOG_DIR%
echo Node data: %NODE1_DIR% and %NODE2_DIR%
echo Wallet: %WALLET_DIR%
echo.
echo To stop all processes, run: stop-testnet.bat
echo.
echo To check mempool entries on Node 1 (should show txs if propagated):
echo   qdagctl -s %NODE1_RPC% --simnet getmempoolentries
echo.
echo To check mempool entries on Node 2 (should show txs if propagated from Node 1):
echo   qdagctl -s %NODE2_RPC% --simnet getmempoolentries
echo.
echo To check DAG info on Node 1:
echo   qdagctl -s %NODE1_RPC% --simnet getblockdaginfo
echo.
echo ================================================================================

endlocal