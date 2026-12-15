@echo off
setlocal

set "VRCDP_SELF=%~f0"
set "VRCDP_ARGS=%*"

if /i "%~1"=="status" goto run

powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "if (([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { exit 1 }; $q = [char]34; $arguments = '/c ' + $q + $env:VRCDP_SELF + $q; if ($env:VRCDP_ARGS) { $arguments += ' ' + $env:VRCDP_ARGS }; Start-Process -FilePath 'cmd.exe' -ArgumentList $arguments -Verb RunAs; exit 0"
if errorlevel 1 goto elevated
exit /b 0

:elevated
if not "%~1"=="" goto run

:menu
echo ============================================
echo  VRCDancePreloader hosts mode
echo ============================================
echo   1. Apply hosts (use hosts mode)
echo   2. Restore hosts
echo   3. Show status
echo   0. Exit
echo.
set /p choice=Select [0-3]:
echo.
if "%choice%"=="1" powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0hosts-mode.ps1" -Action apply
if "%choice%"=="2" powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0hosts-mode.ps1" -Action restore
if "%choice%"=="3" powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0hosts-mode.ps1" -Action status
if "%choice%"=="0" exit /b 0
echo.
pause
exit /b 0

:run
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0hosts-mode.ps1" %*
exit /b %errorlevel%
