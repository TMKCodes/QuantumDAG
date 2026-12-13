@echo off
setlocal EnableDelayedExpansion

echo ================================================================================
echo QDAG Testnet Stopper
echo ================================================================================
echo.

REM Kill all qdag-related processes
echo Stopping QDAG processes...
taskkill /FI "WINDOWTITLE eq QDAG-Node1" /T /F 2>nul
taskkill /FI "WINDOWTITLE eq QDAG-Node2" /T /F 2>nul
taskkill /FI "WINDOWTITLE eq QDAG-Miner1" /T /F 2>nul
taskkill /FI "WINDOWTITLE eq QDAG-Miner2" /T /F 2>nul
taskkill /FI "WINDOWTITLE eq QDAG-Rothschild" /T /F 2>nul

REM Also kill by image name as fallback
taskkill /IM qdag.exe /F 2>nul
taskkill /IM qdagminer.exe /F 2>nul
taskkill /IM rothschild.exe /F 2>nul

echo.
echo All QDAG processes stopped.
echo.
echo To clean up test data, run: cleanup-testnet.bat
echo ================================================================================

endlocal