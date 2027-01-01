@echo off
setlocal EnableExtensions DisableDelayedExpansion
chcp 65001 >nul
py -3 -E -s -B -c "import sys, tkinter; sys.exit(sys.version_info < (3,10))" >nul 2>&1
if not errorlevel 1 goto launcher
python -E -s -B -c "import sys, tkinter; sys.exit(sys.version_info < (3,10))" >nul 2>&1
if errorlevel 1 goto missing
python -E -s -B "%~dp0haven_start.py"
goto done

:launcher
py -3 -E -s -B "%~dp0haven_start.py"

:done
if not errorlevel 1 exit /b 0
echo 未能启动专用环境。请检查账户隔离和守护服务。
pause
exit /b 1

:missing
echo 需要 Python 3.10 或更高版本，并包含 Tcl/Tk 组件。
pause
exit /b 2
