#!/usr/bin/python3
"""Minimal VNC client for the R3 P0 harness.

Speaks RFB 3.8 with VncAuth over a command's stdin/stdout, the way the
controller streams a Desktop's vnc.sock over SSH (`exec socat STDIO
UNIX-CONNECT:...`). The password is read from this script's stdin, never
argv, and never printed. Prints one JSON line: ok, width, height, and the
step that failed.
Usage: rfb.py SOCKET_PATH SSH_ARGS...   (password on stdin)
"""
import json
import struct
import subprocess
import sys


def des_cipher(key):
    try:
        from Cryptodome.Cipher import DES
    except ImportError:
        from Crypto.Cipher import DES
    return DES.new(key, DES.MODE_ECB)


def vnc_key(password):
    raw = password.encode()[:8].ljust(8, b'\0')
    return bytes(int('{:08b}'.format(b)[::-1], 2) for b in raw)


def main():
    password = sys.stdin.readline().strip()
    path = sys.argv[1]
    ssh = sys.argv[2:]
    proc = subprocess.Popen(ssh + ['exec socat STDIO UNIX-CONNECT:' + path], stdin=subprocess.PIPE,
                            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    out, step = {'ok': False}, 'banner'

    def read(n):
        data = b''
        while len(data) < n:
            chunk = proc.stdout.read(n - len(data))
            if not chunk:
                raise EOFError(step)
            data += chunk
        return data

    def write(data):
        proc.stdin.write(data)
        proc.stdin.flush()

    try:
        banner = read(12)
        if not banner.startswith(b'RFB '):
            raise ValueError('banner')
        write(b'RFB 003.008\n')
        step = 'security'
        count = read(1)[0]
        if count == 0:
            raise ValueError('server refused')
        types = list(read(count))
        out['security_types'] = types
        if 2 not in types:
            raise ValueError('no VncAuth')
        write(b'\x02')
        step = 'auth'
        challenge = read(16)
        write(des_cipher(vnc_key(password)).encrypt(challenge))
        result = struct.unpack('>I', read(4))[0]
        if result != 0:
            raise ValueError('auth rejected')
        step = 'init'
        write(b'\x01')
        width, height = struct.unpack('>HH', read(4))
        read(16)
        name_len = struct.unpack('>I', read(4))[0]
        read(name_len)
        out.update(width=width, height=height)
        step = 'frame'
        write(struct.pack('>BBHHHH', 3, 0, 0, 0, width, height))
        while True:
            kind = read(1)[0]
            if kind == 0:
                read(1)
                rects = struct.unpack('>H', read(2))[0]
                out['rects'] = rects
                break
            if kind == 1:  # SetColourMapEntries
                read(1)
                _, n = struct.unpack('>HH', read(4))
                read(6 * n)
            elif kind == 2:  # Bell
                continue
            elif kind == 3:  # ServerCutText
                read(3)
                read(struct.unpack('>I', read(4))[0])
            else:
                raise ValueError('message %d' % kind)
        out['ok'] = True
        step = 'done'
    except Exception as error:  # noqa: BLE001
        out['error'] = '%s:%s' % (step, type(error).__name__ if not isinstance(error, ValueError) else error)
    finally:
        try:
            proc.kill()
        except OSError:
            pass
    print(json.dumps(out, sort_keys=True))


if __name__ == '__main__':
    main()
