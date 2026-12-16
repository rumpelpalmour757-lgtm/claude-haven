# v2: also sets server.account from DESKTOP_ACCOUNT, as main() does from c40aae8 on.
# Real-kernel cgroup check of desktop-files.py FileServer (Haven R3 #1).
# Usage (as cage, already placed in its unit cgroup by the wrapper):
#   python3 files-cgroup-server.py <desktop-files.py> <socket> <state-dir>
# Runs the version's real FileServer + Handler + Broker the way main() does
# (require_cgroup=True, own_cgroup read from the kernel) and writes the
# chooser request id to <state-dir>/key once listening.
import importlib.util, os, sys, threading
from pathlib import Path
src, sock, state = sys.argv[1], sys.argv[2], Path(sys.argv[3])
spec = importlib.util.spec_from_file_location('desktop_files', src)
files = importlib.util.module_from_spec(spec); spec.loader.exec_module(files)
Path(sock).unlink(missing_ok=True)
broker = files.Broker(str(state / 'uploads'))
server = files.FileServer(sock, files.Handler)
if hasattr(files, 'read_cgroup'):
    server.require_cgroup = True
    server.own_cgroup = files.read_cgroup('self')
os.chmod(sock, 0o600)
server.broker = broker
if hasattr(files, "desktop_account"):
    server.account = files.desktop_account()  # as main(): DESKTOP_ACCOUNT from the unit
key = broker.start('chooser')['id']
(state / 'own-cgroup').write_text(str(getattr(server, 'own_cgroup', None)))
(state / 'key').write_text(key)
def report():
    import time
    while True:
        time.sleep(0.2)
        names = [Path(p).name for p in broker.get(key).get('files', [])] if broker.get(key) else []
        (state / 'files.tmp').write_text('\n'.join(names)); os.replace(state / 'files.tmp', state / 'files')
threading.Thread(target=report, daemon=True).start()
server.serve_forever()
