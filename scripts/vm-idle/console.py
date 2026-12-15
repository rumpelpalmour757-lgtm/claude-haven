"""One disposable emulator with a PTY on its serial input. Linux only."""
import os
import signal
import subprocess
import sys
import tty

master, slave = os.openpty()
tty.setraw(slave)
guest = subprocess.Popen(["./mini-rv32ima", "-f", "Image"], stdin=slave)
os.close(slave)
try:
    for line in sys.stdin.buffer:
        if guest.poll() is not None:
            sys.exit(guest.returncode or 1)
        if line.startswith(b"@"):
            if line == b"@pause\n":
                guest.send_signal(signal.SIGSTOP)
            elif line == b"@resume\n":
                guest.send_signal(signal.SIGCONT)
            elif line != b"@status\n":
                raise ValueError("Unknown instruction")
            with open(f"/proc/{guest.pid}/status", encoding="ascii") as f:
                state = next(r.split()[1] for r in f if r.startswith("State:"))
            os.write(3, (state+"\n").encode())
        else:
            if os.write(master,line) != len(line):
                raise RuntimeError("short serial write")
finally:
    guest.kill()
    guest.wait()
    os.close(master)
