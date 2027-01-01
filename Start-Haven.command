#!/bin/sh
set -eu
cd "$(dirname "$0")"
python=/Library/Frameworks/Python.framework/Versions/Current/bin/python3
if ! "$python" -I -B -c 'import sys, tkinter; sys.exit(sys.version_info < (3, 10))'; then
    echo '请先安装包含 Tk 的 Python 3.10 或更高版本。'
    exit 2
fi
exec "$python" -E -s -B ./haven_start.py
