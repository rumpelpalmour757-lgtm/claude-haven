#!/usr/bin/env python3
"""R3 test probe (test branch only): from the calling process, try every given
opener socket and send one fictional /new request. Prints one JSON line per
socket: reachable or the error, and the HTTP status if a request went through.
Usage: probe-opener.py '<json body>' <socket> [<socket> ...]"""
import json, os, socket, sys

body = sys.argv[1].encode()
groups = sorted(os.getgroups())
for path in sys.argv[2:]:
    out = {"socket": path, "uid": os.getuid(), "groups": groups}
    s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    s.settimeout(5)
    try:
        s.connect(path)
        s.sendall(b"POST /new HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n" % len(body) + body)
        reply = b""
        while chunk := s.recv(4096):
            reply += chunk
        out["status"] = int(reply.split(b" ", 2)[1])
    except OSError as error:
        out["error"] = type(error).__name__ + ":" + (os.strerror(error.errno) if error.errno else str(error))
    finally:
        s.close()
    print(json.dumps(out))
