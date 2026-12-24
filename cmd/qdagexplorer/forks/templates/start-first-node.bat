@echo off
rem Starts the very first node of the network, which may mine before it has any peers.
cd /d "%~dp0"
".\{{.ID}}-node.exe" --appdir=data --configfile=data\node.conf --utxoindex --allow-submit-block-when-not-synced %*
pause
