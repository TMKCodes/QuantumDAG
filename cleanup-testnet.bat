@echo off
setlocal EnableDelayedExpansion

echo ================================================================================
echo QDAG Testnet Cleanup
echo ================================================================================
echo.

set PROJECT_ROOT=%~dp0
set TESTNET_DIR=%PROJECT_ROOT%\testnet

if exist "%TESTNET_DIR%" (
    echo Removing testnet directory: %TESTNET_DIR%
    rmdir /s /q "%TESTNET_DIR%"
    echo   Done.
) else (
    echo Testnet directory does not exist. Nothing to clean.
)

echo.
echo ================================================================================

endlocal