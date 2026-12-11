@echo off
cd /d "%~dp0"
go build -o gdag.exe .
gdag.exe --version
