@echo off
setlocal
set "VRCDP_SELF=%~f0"
set "VRCDP_ARGS=%*"

powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "if (([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { exit 1 }; $q = [char]34; $arguments = '/c ' + $q + $env:VRCDP_SELF + $q; if ($env:VRCDP_ARGS) { $arguments += ' ' + $env:VRCDP_ARGS }; Start-Process -FilePath 'cmd.exe' -ArgumentList $arguments -Verb RunAs; exit 0"
if errorlevel 1 goto run
exit /b 0

:run
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0fix-hosts.ps1" %*
echo.
pause
exit /b %errorlevel%
