#!/usr/bin/python3
"""Send one QMP command to the test VM. Usage: qmp.py SOCKET COMMAND [JSON-ARGS]
Prints the reply's return value (or error) as JSON."""
import json
import socket
import sys


def main():
    sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    sock.settimeout(30)
    sock.connect(sys.argv[1])
    stream = sock.makefile('rw')
    stream.readline()  # greeting

    def call(command, arguments=None):
        message = {'execute': command}
        if arguments:
            message['arguments'] = arguments
        stream.write(json.dumps(message) + '\n')
        stream.flush()
        while True:
            reply = json.loads(stream.readline())
            if 'return' in reply or 'error' in reply:
                return reply

    call('qmp_capabilities')
    reply = call(sys.argv[2], json.loads(sys.argv[3]) if len(sys.argv) > 3 else None)
    print(json.dumps(reply.get('return', reply)))


if __name__ == '__main__':
    main()
