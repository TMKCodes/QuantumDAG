@echo off
cd /d "%~dp0"
go build -o qdag.exe .
qdag.exe --version
