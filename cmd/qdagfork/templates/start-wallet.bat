@echo off
rem Creates a wallet the first time, then keeps it connected to the node on this computer.
cd /d "%~dp0"
if exist data\wallet.json goto run
if not exist data mkdir data
".\{{.ID}}-wallet.exe" create --keys-file=data\wallet.json
if errorlevel 1 goto end
:run
".\{{.ID}}-wallet.exe" start-daemon --keys-file=data\wallet.json %*
:end
pause
