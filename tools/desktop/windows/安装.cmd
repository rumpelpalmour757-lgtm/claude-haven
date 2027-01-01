@echo off
setlocal
"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe" -NoLogo -NoProfile -File "%~dp0Haven-Setup.ps1" -Action Install
if errorlevel 1 pause
