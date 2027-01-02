"""Try to leak past the real v2rayN TUN on a disposable GitHub Windows runner, layer by layer.

Each attempt binds to the physical adapter, as WebRTC and some programs do. The node refuses
UDP, so any STUN answer must have gone around the tunnel. Only 'out' or 'stopped' is printed,
never an address. Never run this on your own computer.
"""
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import queue
import secrets
import socket
import subprocess
import tempfile
from threading import Event, Thread
import time

import recovery_live as live
from recovery_live import FILES, nr, ps, until
import leak_guard

PAGE = b"""<!doctype html><meta charset=utf-8><script>(async () => {
  let found = [], note = '';
  try { await navigator.mediaDevices.getUserMedia({audio: true}); } catch (e) { note = e.name; }
  const pc = new RTCPeerConnection({iceServers: [{urls: ['stun:stun.l.google.com:19302', 'stun:stun.cloudflare.com:3478']}]});
  pc.onicecandidate = (e) => { if (e.candidate) found.push(e.candidate.type); };
  pc.createDataChannel('x'); await pc.setLocalDescription(await pc.createOffer());
  await new Promise((done) => setTimeout(done, 9000));
  await fetch('/done', {method: 'POST', body: JSON.stringify({found, note})});
})();</script>"""


def browser():
    """How many addresses a STUN server saw from a real Edge that may use every adapter."""
    answer = queue.Queue()

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            self.send_response(200)
            self.end_headers()
            self.wfile.write(PAGE)

        def do_POST(self):
            answer.put(json.loads(self.rfile.read(int(self.headers['Content-Length']))))
            self.send_response(204)
            self.end_headers()

        def log_message(self, *_):
            pass

    site = HTTPServer(('127.0.0.1', 0), Handler)
    Thread(target=site.serve_forever, daemon=True).start()
    edge = Path(os.environ['ProgramFiles(x86)']) / 'Microsoft/Edge/Application/msedge.exe'
    child = subprocess.Popen([edge, '--headless=new', '--no-first-run', '--use-fake-ui-for-media-stream',
                              '--use-fake-device-for-media-stream', f'--user-data-dir={tempfile.mkdtemp()}',
                              f'http://127.0.0.1:{site.server_port}/'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        result = answer.get(timeout=60)
    finally:
        subprocess.run(['taskkill.exe', '/F', '/T', '/PID', str(child.pid)], stdout=subprocess.DEVNULL,
                       stderr=subprocess.DEVNULL)
        site.shutdown()
    assert result['found'], ('The page gathered nothing at all', result['note'])
    return result['found'].count('srflx')


def attempt(work):
    """'out', 'stopped' (Windows refused it) or 'silent'."""
    try:
        work()
        return 'out'
    except OSError as error:
        return 'stopped' if getattr(error, 'winerror', None) == 10013 else 'silent'


def attempts(physical):
    def tcp():
        with socket.create_connection(('1.1.1.1', 443), 6, source_address=(physical, 0)):
            pass

    def udp(server, data):
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
            sock.settimeout(4)
            sock.bind((physical, 0))
            sock.sendto(data, server)
            assert sock.recv(2048)

    def six():
        with socket.socket(socket.AF_INET6, socket.SOCK_STREAM) as sock:
            sock.settimeout(4)
            sock.bind(('2001:db8:77::10', 0))
            sock.connect(('2606:4700:4700::1111', 443))

    query = secrets.token_bytes(2) + bytes.fromhex('01000001000000000000') + b'\x07example\x03com\x00\x00\x01\x00\x01'
    stun = bytes.fromhex('000100002112a442') + secrets.token_bytes(12)
    return {'direct connection': attempt(tcp), 'lookup at another server': attempt(lambda: udp(('8.8.8.8', 53), query)),
            'direct UDP as WebRTC uses it': attempt(lambda: udp(('162.159.207.0', 3478), stun)),
            'IPv6 over the physical adapter': attempt(six)}


def web(url='https://www.iana.org/'):
    return subprocess.run(['curl.exe', '--noproxy', '*', '-s', '-m', '12', '-o', 'NUL', url], timeout=20).returncode == 0


class Service:
    """The real background loop with one chosen protection."""

    def __init__(self, level):
        FILES.write('settings.json', {'mode': 'off', 'protect': level})
        self.stop = Event()
        self.thread = Thread(target=nr.run, args=(FILES, self.stop))
        self.thread.start()

    def end(self):
        self.stop.set()
        self.thread.join(timeout=40)


def main():
    world = live.start([{'network': 'udp', 'action': 'reject'}])
    physical = ps(f"(Get-NetIPAddress -InterfaceAlias '{world.adapter}' -AddressFamily IPv4).IPAddress")
    # The runner has no IPv6. A documentation address is enough to see whether Windows refuses the attempt.
    ps(f"New-NetIPAddress -InterfaceAlias '{world.adapter}' -IPAddress 2001:db8:77::10 -PrefixLength 64 | Out-Null; "
       f"New-NetRoute -InterfaceAlias '{world.adapter}' -DestinationPrefix ::/0 -NextHop 2001:db8:77::1 | Out-Null")
    time.sleep(4)
    service = None
    try:
        open_ = attempts(physical)
        print('without protection', open_, 'browser addresses seen outside', browser(), flush=True)
        assert open_['direct connection'] == 'out', 'The test itself has no teeth'

        service = Service('normal')
        until(lambda: leak_guard.state() == 'normal', 90, 'normal protection')
        now = attempts(physical)
        assert set(now.values()) == {'stopped'}, now
        seen = browser()
        assert seen == 0, seen
        assert web() and web('https://github.com/') and web('https://www.baidu.com/')
        print('PASS layers 1 to 3: every way around is refused, pages through the tunnel and direct sites work', flush=True)
        print('checks', leak_guard.checks(), flush=True)
        live.stop_all()
        seconds = until(lambda: leak_guard.state() == 'off', 60, 'normal protection ends with the tunnel')
        assert web()
        print(f'PASS tunnel gone: normal protection lets go after {seconds:.0f} s, no outage of its own', flush=True)
        service.end()

        world.server = world.node()
        client = subprocess.Popen([world.exe], cwd=world.folder)
        service = Service('strict')
        until(lambda: leak_guard.state() == 'strict', 120, 'strict protection')
        assert web()
        client.kill()
        ps('Get-Process sing-box, xray -ErrorAction SilentlyContinue | Stop-Process -Force')
        time.sleep(5)
        for _ in range(3):
            assert not web(), 'Strict protection let a page through'
        now = attempts(physical)
        assert set(now.values()) == {'stopped'}, now
        service.end()  # The background program is not needed for it to hold.
        assert leak_guard.state() == 'strict' and not web()
        print('PASS layer 4: proxy killed, nothing leaves, also without the background program', now, flush=True)
        client = subprocess.Popen([world.exe], cwd=world.folder)
        seconds = until(web, 120, 'proxy back')
        print(f'PASS layer 4: proxy started again, back after {seconds:.0f} s without touching the protection', flush=True)

        leak_guard.strict([world.folder / 'bin/xray/xray.exe', world.folder / 'bin/sing_box/sing-box.exe'], gate=True)
        assert leak_guard.state() == 'closed' and not web()
        service = Service('gate')
        seconds = until(lambda: leak_guard.state() == 'open', 120, 'gate')
        assert web()
        print(f'PASS layer 5: closed until the checks passed, open after {seconds:.0f} s', flush=True)
        world.server.kill()  # A failing check later on must not close it again.
        time.sleep(25)
        assert leak_guard.state() == 'open'
        world.server = world.node()
        until(web, 60, 'line back')
        print('PASS layer 5: later failures do not close it', flush=True)
        service.end()
        live.stop_all()
        assert not web()
        leak_guard.release()
        assert leak_guard.state() == 'off'
        until(web, 20, 'network given back')
        print('PASS one step gives the network back', flush=True)
    finally:
        if service:
            service.stop.set()
        leak_guard.release()
        live.stop_all()
    print('NOT TESTED a restart of the computer, a real IPv6 line, Wi-Fi and mobile adapters', flush=True)


if __name__ == '__main__':
    main()
