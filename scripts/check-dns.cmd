@echo off
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0check-dns.ps1" %*
echo.
pause
