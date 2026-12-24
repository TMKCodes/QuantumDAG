@echo off
rem Mines with this computer's processor to the address you enter.
cd /d "%~dp0"
set "address=%~1"
if "%address%"=="" set /p "address=Address to mine to ({{.AddressPrefix}}:...): "
".\{{.ID}}-miner.exe" --mine-when-not-synced --miningaddr=%address%
pause
