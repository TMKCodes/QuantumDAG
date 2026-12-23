@echo off
rem Starts a node that joins the running network.
cd /d "%~dp0"
".\{{.ID}}-node.exe" --appdir=data --configfile=data\node.conf --utxoindex %*
pause
