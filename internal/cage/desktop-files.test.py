import http.client
import importlib.util
import io
import json
import os
import shlex
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest.mock import Mock, patch

spec = importlib.util.spec_from_file_location('desktop_files', Path(__file__).with_name('desktop-files.py'))
files = importlib.util.module_from_spec(spec)
spec.loader.exec_module(files)


class FileBrokerTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.delivered = []
        self.broker = files.Broker(self.temp.name, lambda request, paths: self.delivered.append((request, paths)))

    def test_original_bytes_names_and_lazy_reads(self):
        key = self.broker.start('chooser', multiple=True)['id']
        for name, data in [('视频 #+%.mp4', bytes(range(256)) * 32768), ('空文档.txt', b'')]:
            self.broker.receive(key, name, iter(lambda: stream.read(65536), b'') if (stream := io.BytesIO(data)) else [])
        self.assertEqual(self.broker.snapshot()['uploads'][0]['target'], 'desktop')
        self.broker.finish(key)
        paths = self.delivered[0][1]
        self.assertEqual(Path(paths[0]).name, '视频 #+%.mp4')
        self.assertEqual(Path(paths[0]).read_bytes(), bytes(range(256)) * 32768)
        self.assertEqual(Path(paths[1]).read_bytes(), b'')
        self.assertEqual(self.broker.snapshot()['uploads'], [])

    def test_single_selection_invalid_names_and_cancel_midstream(self):
        key = self.broker.start('chooser', multiple=False)['id']
        for name in ['../secret', 'a/b', 'a\\b', '..', 'a\x00b', 'photo\u202Egnp.exe', 'CON', 'nul.txt', 'a.exe.', 'a.exe ', 'x<y>.txt', 'bad\x7f.txt']:
            with self.assertRaises(ValueError, msg=f'expected rejection for {name!r}'):
                self.broker.receive(key, name, [b'bad'])
        self.broker.receive(key, 'one.txt', [b'one'])
        with self.assertRaises(ValueError): self.broker.receive(key, 'two.txt', [b'two'])
        self.broker.cancel(key)
        self.assertIsNone(self.delivered[-1][1])
        key = self.broker.start('paste')['id']
        def chunks():
            yield b'partial'
            self.broker.cancel(key)
            yield b'rejected'
        with self.assertRaises(ValueError): self.broker.receive(key, 'video.mp4', chunks())
        self.assertFalse((Path(self.temp.name) / key).exists())
        with self.assertRaises(ValueError): self.broker.finish(key)

    def test_failed_delivery_cleans_batch(self):
        key = self.broker.start('drop')['id']
        self.broker.receive(key, 'video.mp4', [b'content'])
        def fail(*_): raise ValueError('target closed')
        self.broker.deliver = fail
        with self.assertRaisesRegex(ValueError, 'target closed'): self.broker.finish(key)
        self.assertFalse((Path(self.temp.name) / key).exists())

    def test_image_preparation_retains_focus_and_releases_received_bytes(self):
        context = 'a' * 32
        received = []
        def paste(paths, expected_context=None):
            received.append((Path(paths[0]).read_bytes(), expected_context))
        with patch.object(files, 'image_context', lambda: context), patch.object(files, 'paste_files', paste):
            key = self.broker.start('image')['id']
            self.broker.receive(key, 'image.png', [b'PNG fixture'])
            with self.assertRaises(ValueError):
                self.broker.finish(key)
            self.broker.finish_image(key)
            self.assertEqual(received, [(b'PNG fixture', 'a' * 32)])
            self.assertFalse((Path(self.temp.name) / key).exists())
            key = self.broker.start('image')['id']
            self.broker.receive(key, 'image.png', [b'old image'])
            context = 'b' * 32
            with self.assertRaisesRegex(ValueError, '接收位置已变化'):
                self.broker.finish_image(key)
            self.assertEqual(len(received), 1)
            self.assertFalse((Path(self.temp.name) / key).exists())

    def test_directory_selection_returns_live_directory_without_copying(self):
        project = Path(self.temp.name) / '项目 #+%'
        project.mkdir()
        (project / 'keep.txt').write_text('project data')
        key = self.broker.start('chooser', multiple=False, directory=True)['id']
        self.assertTrue(self.broker.snapshot()['uploads'][0]['directory'])
        with self.assertRaises(ValueError): self.broker.receive(key, 'file.txt', [b'wrong mode'])
        with self.assertRaises(ValueError): self.broker.choose_directory(key, str(project / 'missing'))
        with self.assertRaises(ValueError): self.broker.choose_directory(key, 'relative')
        self.broker.choose_directory(key, str(project))
        self.assertEqual(self.delivered[-1][1], [str(project)])
        self.assertEqual(self.broker.snapshot()['uploads'], [])
        self.assertEqual((project / 'keep.txt').read_text(), 'project data')
        key = self.broker.start('chooser', multiple=False, directory=True)['id']
        self.broker.cancel(key)
        self.assertIsNone(self.delivered[-1][1])
        self.assertTrue(project.is_dir())
        key = self.broker.start('chooser')['id']
        with self.assertRaises(ValueError): self.broker.choose_directory(key, str(project))

    def test_open_snapshot_suppresses_misleading_name(self):
        document = Path(self.temp.name) / 'photo\u202egnp.txt'
        document.write_bytes(b'document')
        key = self.broker.open_path(str(document), 'reveal')['id']
        self.assertEqual(self.broker.snapshot()['opens'], [{'id': key, 'name': ''}])
        self.assertEqual(self.broker.claim_open(key)['path'], str(document.resolve()))

    def test_local_file_uri_and_relative_folder_become_single_use_requests(self):
        document = Path(self.temp.name) / '报告 #+%.docx'
        document.write_bytes(b'document')
        key = self.broker.open_path(document.as_uri(), 'reveal')['id']
        self.assertEqual(self.broker.snapshot()['opens'], [{'id': key, 'name': document.name}])
        # Two native windows must not launch the same action twice.
        results = []
        threads = [threading.Thread(target=lambda: results.append(self.broker.claim_open(key))) for _ in range(2)]
        for thread in threads: thread.start()
        for thread in threads: thread.join()
        self.assertEqual(sum(r.get('handled', False) for r in results), 1)
        self.assertIn({'id': key, 'path': str(document.resolve()), 'action': 'reveal'}, results)
        self.broker.complete_open(key)
        self.assertEqual(self.broker.snapshot()['opens'], [])
        self.assertEqual(self.broker.claim_open(key), {'handled': True})
        for path in ['', 'file://remote-host/etc/passwd', document.as_uri() + '?invalid', 'https://example.com']:
            with self.assertRaises((ValueError, OSError)):
                self.broker.open_path(path)

    def test_claim_open_forwards_download_metadata(self):
        document = Path(self.temp.name) / '汇报.pptx'
        document.write_bytes(b'ppt')
        class StubDownloads:
            def resolve_open(self, path):
                return {'path': '/shared/Downloads/汇报.pptx', 'download_id': '11111111-1111-1111-1111-111111111111', 'directory': True}
        broker = files.Broker(Path(self.temp.name) / 'with-dl', downloads=StubDownloads())
        key = broker.open_path(str(document), 'reveal')['id']
        claimed = broker.claim_open(key)
        self.assertEqual(claimed, {
            'id': key,
            'path': '/shared/Downloads/汇报.pptx',
            'action': 'reveal',
            'download_id': '11111111-1111-1111-1111-111111111111',
            'directory': True,
        })

    def test_portal_failure_timeout_and_close_release_requests(self):
        chooser = self.broker.start('chooser')['id']
        self.broker.complete_open(chooser)
        self.assertIn(chooser, self.broker.requests)
        self.broker.cancel(chooser)
        key = self.broker.open_path(self.temp.name, 'reveal', handle='/request/test')['id']
        self.broker.claim_open(key)
        self.broker.complete_open(key, 'permission denied')
        self.assertIsNone(self.delivered[-1][1])
        key = self.broker.open_path(self.temp.name, handle='/request/timeout')['id']
        self.broker.requests[key]['created'] -= 61
        self.assertEqual(self.broker.snapshot()['opens'], [])
        self.assertNotIn(key, self.broker.requests)
        self.assertIsNone(self.delivered[-1][1])

    @unittest.skipUnless(sys.platform == 'linux' and hasattr(socket, 'SO_PEERCRED'),
                         'requires Linux SO_PEERCRED')
    def test_file_server_peer_policy(self):
        # Keep the real socket integration test below. This also exercises
        # kernel credential read failures without needing a second local user.
        server = files.FileServer.__new__(files.FileServer)
        server.proc_root = self.fake_proc({
            'self': '0::/system.slice/desktop-session.service\n',
            '100': '0::/system.slice/desktop-session.service\n',
        })
        peer = Mock()
        uid = os.geteuid()
        peer.getsockopt.return_value = files.struct.pack('3i', 100, uid, 100)
        self.assertTrue(server.verify_request(peer, None))
        peer.getsockopt.return_value = files.struct.pack('3i', 101, uid + 1, 100)
        self.assertFalse(server.verify_request(peer, None))
        peer.getsockopt.return_value = b''
        self.assertFalse(server.verify_request(peer, None))
        peer.getsockopt.side_effect = OSError('peer unavailable')
        self.assertFalse(server.verify_request(peer, None))

    def fake_proc(self, entries, no_new_privs=None):
        # Like the kernel's /proc, every entry has a status file; a process is
        # unconfined unless no_new_privs names it (None leaves status out).
        no_new_privs = no_new_privs or {}
        root = Path(self.temp.name) / 'proc'
        for pid, text in entries.items():
            (root / pid).mkdir(parents=True)
            (root / pid / 'cgroup').write_text(text)
            flag = no_new_privs.get(pid, 0)
            if flag is not None:
                (root / pid / 'status').write_text('Name:\tpeer\nNoNewPrivs:\t%d\nSeccomp:\t0\n' % flag)
        return str(root)

    def test_cgroup_parsing_prefers_unified_hierarchy(self):
        root = self.fake_proc({
            '1': '0::/system.slice/desktop-a1.service\n',
            '2': '12:pids:/system.slice\n1:name=systemd:/system.slice/moved.service\n0::/system.slice/desktop-b2.service\n',
            '3': '1:name=systemd:/user.slice/user-1000.slice/session-4.scope\n',
            '4': 'garbage\n',
        })
        self.assertEqual(files.read_cgroup(1, root), '/system.slice/desktop-a1.service')
        self.assertEqual(files.read_cgroup(2, root), '/system.slice/desktop-b2.service')
        self.assertEqual(files.read_cgroup(3, root), '/user.slice/user-1000.slice/session-4.scope')
        self.assertIsNone(files.read_cgroup(4, root))
        self.assertIsNone(files.read_cgroup(5, root))

    def test_other_desktops_cannot_reach_this_desktop(self):
        own = '/system.slice/desktop-aaaa.service'
        allowed = files.peer_cgroup_allowed
        # This Desktop's own processes, including nested cgroups.
        self.assertTrue(allowed(own, own))
        # The default Desktop under its older unit name is another Desktop.
        self.assertFalse(allowed('/system.slice/cage-claude-desktop.service', own))
        self.assertTrue(allowed('/system.slice/cage-claude-desktop.service/app', '/system.slice/cage-claude-desktop.service'))
        self.assertTrue(allowed(own + '/app', own))
        # The host controller's SSH session and an sshd without PAM sessions.
        self.assertTrue(allowed('/user.slice/user-1000.slice/session-7.scope', own))
        self.assertTrue(allowed('/system.slice/ssh.service', own))
        # Host-run Desktop installation and start operations.
        self.assertTrue(allowed('/system.slice/desktop-operation.service', own))
        # Another account Desktop, a plugin application Desktop, the default
        # Desktop, a name sharing this unit's prefix, and `systemd-run --user`.
        for peer in ['/system.slice/desktop-bbbb.service',
                     '/system.slice/desktop-bbbb.service/app',
                     '/system.slice/desktop-session.service',
                     '/system.slice/desktop-aaaabbbb.service',
                     '/system.slice/desktop-operation.service2.service',
                     '/user.slice/user-1000.slice/user@1000.service/app.slice/run-u5.service']:
            self.assertFalse(allowed(peer, own), peer)
        self.assertFalse(allowed(None, own))
        # Outside a unit (development, containers) other Desktops stay refused.
        self.assertTrue(allowed('/user.slice/user-1000.slice/session-7.scope', '/'))
        self.assertFalse(allowed('/system.slice/desktop-bbbb.service', '/'))

    @unittest.skipUnless(sys.platform == 'linux' and hasattr(socket, 'SO_PEERCRED'),
                         'requires Linux SO_PEERCRED')
    def test_file_server_refuses_same_user_peer_from_another_desktop(self):
        server = files.FileServer.__new__(files.FileServer)
        server.proc_root = self.fake_proc({
            'self': '0::/system.slice/desktop-aaaa.service\n',
            '200': '0::/system.slice/desktop-aaaa.service\n',
            '201': '0::/system.slice/desktop-bbbb.service\n',
            '202': '0::/user.slice/user-1000.slice/session-3.scope\n',
            '203': '0::/user.slice/user-1000.slice/user@1000.service/app.slice/run-x.service\n',
        })
        uid = os.geteuid()
        peer = Mock()
        for pid, expected in [(200, True), (201, False), (202, True), (203, False), (204, False)]:
            peer.getsockopt.return_value = files.struct.pack('3i', pid, uid, 100)
            self.assertIs(server.verify_request(peer, None), expected, pid)
        # Once the broker knows its unit, a later failed read keeps the check.
        server.proc_root = str(Path(self.temp.name) / 'no-proc')
        peer.getsockopt.return_value = files.struct.pack('3i', 201, uid, 100)
        self.assertFalse(server.verify_request(peer, None))
        # A broker that never had a readable cgroup (not Linux) uses the UID only.
        fresh = files.FileServer.__new__(files.FileServer)
        fresh.proc_root = server.proc_root
        self.assertTrue(fresh.verify_request(peer, None))
        # The guest broker requires its own unit: while it cannot read it,
        # every peer is refused, even one from the same unit.
        guest = files.FileServer.__new__(files.FileServer)
        guest.require_cgroup = True
        guest.proc_root = server.proc_root
        for pid in (200, 201, 202):
            peer.getsockopt.return_value = files.struct.pack('3i', pid, uid, 100)
            self.assertFalse(guest.verify_request(peer, None), pid)
        # Once its unit can be read, the normal check applies.
        guest.proc_root = str(Path(self.temp.name) / 'proc')
        for pid, expected in [(200, True), (201, False)]:
            peer.getsockopt.return_value = files.struct.pack('3i', pid, uid, 100)
            self.assertIs(guest.verify_request(peer, None), expected, pid)

    @unittest.skipUnless(sys.platform == 'linux' and hasattr(socket, 'SO_PEERCRED'),
                         'requires Linux SO_PEERCRED')
    def test_confined_terminal_of_another_account_cannot_reach_this_desktop(self):
        # Account terminals run in an SSH session scope like the host
        # controller, as the same Linux user, but always with no_new_privs
        # set; the controller reaches the socket through sudo, which cannot
        # run with it.
        uid = os.geteuid()
        peer = Mock()
        for own in ('/system.slice/desktop-alice-test.service', '/system.slice/desktop-session.service'):
            shutil.rmtree(Path(self.temp.name) / 'proc', ignore_errors=True)
            server = files.FileServer.__new__(files.FileServer)
            server.require_cgroup = True
            server.proc_root = self.fake_proc({
                'self': '0::' + own + '\n',
                '300': '0::/user.slice/user-1000.slice/session-7.scope\n',
                '301': '0::/user.slice/user-1000.slice/session-9.scope\n',
                '302': '0::' + own + '/app\n',
                '303': '0::/user.slice/user-1000.slice/session-9.scope\n',
                '304': '0::/system.slice/ssh.service\n',
                '305': '0::/system.slice/desktop-operation.service\n',
            }, no_new_privs={'self': 1, '301': 1, '302': 1, '303': None, '304': 1})
            for pid, expected in [(300, True), (301, False), (302, True), (303, False),
                                  (304, False), (305, True)]:
                peer.getsockopt.return_value = files.struct.pack('3i', pid, uid, 100)
                self.assertIs(server.verify_request(peer, None), expected, (own, pid))

    @unittest.skipUnless(sys.platform == 'linux' and hasattr(socket, 'SO_PEERCRED'),
                         'requires Linux SO_PEERCRED')
    def test_real_socket_refuses_upload_from_another_desktop(self):
        # The kernel reports this test process as the peer. Present it as a
        # process of another Desktop unit, then as one of this Desktop's own.
        proc = self.fake_proc({
            'self': '0::/system.slice/desktop-aaaa.service\n',
            str(os.getpid()): '0::/system.slice/desktop-bbbb.service\n',
        })
        sock_path = Path(self.temp.name) / 'unit.sock'
        server = files.FileServer(str(sock_path), files.Handler)
        server.proc_root = proc
        server.broker = self.broker
        key = self.broker.start('chooser')['id']
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            class UnixConn(http.client.HTTPConnection):
                def connect(self):
                    self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
                    self.sock.settimeout(3)
                    self.sock.connect(str(sock_path))

            def upload():
                conn = UnixConn('localhost')
                try:
                    conn.request('POST', '/upload?id=' + key + '&name=planted.txt', b'ATTACKER', {'Content-Length': '8'})
                    response = conn.getresponse()
                    return response.status, response.read()
                finally:
                    conn.close()

            with self.assertRaises((OSError, http.client.HTTPException)):
                upload()
            self.assertEqual(self.broker.get(key).get('files', []), [])
            (Path(proc) / str(os.getpid()) / 'cgroup').write_text('0::/system.slice/desktop-aaaa.service/app\n')
            status, _ = upload()
            self.assertEqual(status, 200)
            self.assertEqual([Path(path).name for path in self.broker.get(key)['files']], ['planted.txt'])
        finally:
            server.shutdown()
            server.server_close()

    @unittest.skipUnless(sys.platform == 'linux' and hasattr(socket, 'SO_PEERCRED'),
                         'requires Linux SO_PEERCRED')
    def test_file_server_verifies_peer_uid(self):
        sock_path = Path(self.temp.name) / 'peercred.sock'
        server = files.FileServer(str(sock_path), files.Handler)
        server.broker = self.broker
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            class UnixConn(http.client.HTTPConnection):
                def connect(self):
                    self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
                    self.sock.settimeout(3)
                    self.sock.connect(str(sock_path))

            conn = UnixConn('localhost')
            conn.request('GET', '/requests')
            resp = conn.getresponse()
            self.assertEqual(resp.status, 200)
            resp.read()
            conn.close()

            # Simulate a mismatched peer UID: request must be rejected before serving.
            server.expected_uid = os.geteuid() + 1
            conn2 = UnixConn('localhost')
            with self.assertRaises((OSError, http.client.HTTPException)):
                conn2.request('GET', '/requests')
                conn2.getresponse()
            conn2.close()
        finally:
            server.shutdown()
            server.server_close()


@unittest.skipUnless(sys.platform == 'linux' and os.environ.get('DBUS_SESSION_BUS_ADDRESS'),
                     'requires an isolated Linux D-Bus session')
class DesktopFileDBusTests(unittest.TestCase):
    def test_real_filemanager_portal_fd_and_xdg_open(self):
        import gi
        gi.require_version('Gio', '2.0')
        from gi.repository import Gio, GLib
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            document = root / 'Word 报告 #+%.docx'
            document.write_bytes(b'generated document')
            theme_file = root / 'theme-variant'
            theme_file.write_text('dark\n', encoding='utf-8')
            old_theme_env = os.environ.get('THEME_VARIANT_FILE')
            os.environ['THEME_VARIANT_FILE'] = str(theme_file)
            self.addCleanup(lambda: os.environ.__setitem__('THEME_VARIANT_FILE', old_theme_env) if old_theme_env is not None else os.environ.pop('THEME_VARIANT_FILE', None))
            broker = files.Broker(root / 'uploads')
            portal = files.Portal(broker)
            broker.deliver = portal.deliver
            threading.Thread(target=portal.run, daemon=True).start()
            client = Gio.DBusConnection.new_for_address_sync(os.environ['DBUS_SESSION_BUS_ADDRESS'],
                Gio.DBusConnectionFlags.AUTHENTICATION_CLIENT | Gio.DBusConnectionFlags.MESSAGE_BUS_CONNECTION, None, None)

            version = client.call_sync('org.freedesktop.portal.Desktop', files.ROOT,
                'org.freedesktop.DBus.Properties', 'Get', GLib.Variant('(ss)', ('org.freedesktop.portal.Settings', 'version')),
                GLib.VariantType.new('(v)'), Gio.DBusCallFlags.NONE, 5000, None)
            self.assertEqual(version.unpack(), (2,))

            read_outer = client.call_sync('org.freedesktop.portal.Desktop', files.ROOT,
                'org.freedesktop.portal.Settings', 'Read', GLib.Variant('(ss)', ('org.freedesktop.appearance', 'color-scheme')),
                GLib.VariantType.new('(v)'), Gio.DBusCallFlags.NONE, 5000, None)
            self.assertEqual(read_outer.get_child_value(0).get_variant().get_variant().get_uint32(), 1)

            read_one = client.call_sync('org.freedesktop.portal.Desktop', files.ROOT,
                'org.freedesktop.portal.Settings', 'ReadOne', GLib.Variant('(ss)', ('org.freedesktop.appearance', 'color-scheme')),
                GLib.VariantType.new('(v)'), Gio.DBusCallFlags.NONE, 5000, None)
            self.assertEqual(read_one.unpack(), (1,))

            read_all = client.call_sync('org.freedesktop.portal.Desktop', files.ROOT,
                'org.freedesktop.portal.Settings', 'ReadAll', GLib.Variant('(as)', (['org.freedesktop.*'],)),
                GLib.VariantType.new('(a{sa{sv}})'), Gio.DBusCallFlags.NONE, 5000, None)
            self.assertEqual(read_all.unpack(), ({'org.freedesktop.appearance': {'color-scheme': 1}},))

            with self.assertRaises(GLib.Error) as missing_err:
                client.call_sync('org.freedesktop.portal.Desktop', files.ROOT,
                    'org.freedesktop.portal.Settings', 'Read', GLib.Variant('(ss)', ('org.freedesktop.appearance', 'unknown')),
                    GLib.VariantType.new('(v)'), Gio.DBusCallFlags.NONE, 5000, None)
            self.assertIn('org.freedesktop.portal.Error.NotFound', str(missing_err.exception))

            responses, received = [], threading.Event()
            theme_changes, theme_changed = [], threading.Event()
            def response(_connection, _sender, _path, _interface, _signal, parameters):
                responses.append(parameters.unpack())
                received.set()
            def on_setting_changed(_connection, _sender, _path, _interface, _signal, parameters):
                theme_changes.append(parameters.unpack())
                theme_changed.set()
            client.signal_subscribe(None, 'org.freedesktop.portal.Request', 'Response', None, None,
                                    Gio.DBusSignalFlags.NONE, response)
            client.signal_subscribe(None, 'org.freedesktop.portal.Settings', 'SettingChanged', None, None,
                                    Gio.DBusSignalFlags.NONE, on_setting_changed)
            client.call_sync('org.freedesktop.FileManager1', '/org/freedesktop/FileManager1',
                'org.freedesktop.FileManager1', 'ShowItems', GLib.Variant('(ass)', ([document.as_uri()], '')),
                None, Gio.DBusCallFlags.NONE, 5000, None)
            key = broker.snapshot()['opens'][0]['id']
            self.assertEqual(broker.claim_open(key)['path'], str(document))
            broker.complete_open(key)

            for failure in (False, True):
                descriptors = Gio.UnixFDList.new()
                with document.open('rb') as source:
                    index = descriptors.append(source.fileno())
                result, _ = client.call_with_unix_fd_list_sync('org.freedesktop.portal.Desktop', files.ROOT,
                    'org.freedesktop.portal.OpenURI', 'OpenDirectory',
                    GLib.Variant('(sha{sv})', ('', index, {'handle_token': GLib.Variant('s', 'reveal_' + str(failure))})),
                    GLib.VariantType.new('(o)'), Gio.DBusCallFlags.NONE, 5000, descriptors, None)
                key = broker.snapshot()['opens'][0]['id']
                request = broker.claim_open(key)
                self.assertEqual(request['path'], str(document))
                self.assertEqual(request['action'], 'reveal')
                self.assertEqual(broker.requests[key]['handle'], result.unpack()[0])
                received.clear()
                broker.complete_open(key, 'test denied' if failure else '')
                self.assertTrue(received.wait(5))
                self.assertEqual(responses[-1], (2 if failure else 0, {}))

            # Run the actual shell and Python entry points against their private
            # Unix socket. This also exercises Electron's relative `.` fallback.
            sock = root / 'files.sock'
            server = files.FileServer(str(sock), files.Handler)
            server.broker = broker
            server.portal = portal
            threading.Thread(target=server.serve_forever, daemon=True).start()
            old_runtime = os.environ.get('XDG_RUNTIME_DIR')
            os.environ['XDG_RUNTIME_DIR'] = str(root)
            try:
                guest_open = root / 'guest-open.sh'
                local_files = f"{shlex.quote(sys.executable)} {shlex.quote(str(Path(__file__).with_name('desktop-files.py').resolve()))}"
                guest_open.write_text(
                    Path(__file__).with_name('guest-open.sh').read_text(encoding='utf-8').replace('/usr/local/libexec/desktop-files', local_files),
                    encoding='utf-8',
                )
                for argument, want in ((document.as_uri(), str(document)), ('.', str(root))):
                    subprocess.run(['sh', str(guest_open), argument],
                                   cwd=root, check=True, timeout=10)
                    key = broker.snapshot()['opens'][0]['id']
                    self.assertEqual(broker.claim_open(key)['path'], want)
                    broker.complete_open(key)
                class UnixConn(http.client.HTTPConnection):
                    def connect(self):
                        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
                        self.sock.settimeout(5)
                        self.sock.connect(str(sock))
                conn = UnixConn('localhost')
                conn.request('POST', '/appearance', json.dumps({'variant': 'light'}).encode(), {'Content-Type': 'application/json'})
                self.assertEqual(conn.getresponse().status, 200)
                conn.close()
                self.assertTrue(theme_changed.wait(5))
                self.assertEqual(theme_changes[-1], ('org.freedesktop.appearance', 'color-scheme', 2))
                read_after = client.call_sync('org.freedesktop.portal.Desktop', files.ROOT,
                    'org.freedesktop.portal.Settings', 'ReadOne', GLib.Variant('(ss)', ('org.freedesktop.appearance', 'color-scheme')),
                    GLib.VariantType.new('(v)'), Gio.DBusCallFlags.NONE, 5000, None)
                self.assertEqual(read_after.unpack(), (2,))
            finally:
                if old_runtime is None:
                    os.environ.pop('XDG_RUNTIME_DIR', None)
                else:
                    os.environ['XDG_RUNTIME_DIR'] = old_runtime
                server.shutdown()
                server.server_close()
                sock.unlink(missing_ok=True)

    def test_portal_version_four_and_open_socket_resolution(self):
        import socket as sockmod
        root = Path(tempfile.mkdtemp(prefix='cage-portal-v4-'))
        self.addCleanup(shutil.rmtree, root, True)
        # Verify portal advertises FileChooser version 4 for Electron defaultPath support.
        portal_source = Path(__file__).with_name('desktop-files.py').read_text()
        self.assertIn('self.new_uint(4)', portal_source)
        self.assertIn("self.option(options, 'current_name', '') or 'download'", portal_source)
        # Verify open_socket_path prefers $XDG_RUNTIME_DIR/files.sock when present.
        sock_path = root / 'files.sock'
        srv = sockmod.socket(sockmod.AF_UNIX, sockmod.SOCK_STREAM)
        srv.bind(str(sock_path))
        srv.listen(1)
        old_runtime = os.environ.get('XDG_RUNTIME_DIR')
        try:
            os.environ['XDG_RUNTIME_DIR'] = str(root)
            self.assertEqual(files.open_socket_path(), str(sock_path))
            os.environ['XDG_RUNTIME_DIR'] = str(root / 'empty')
            self.assertEqual(files.open_socket_path(), '/run/desktop-session/files.sock')
        finally:
            srv.close()
            if old_runtime is None:
                os.environ.pop('XDG_RUNTIME_DIR', None)
            else:
                os.environ['XDG_RUNTIME_DIR'] = old_runtime


# Runs the broker and its peers as real processes in real cgroups and network
# namespaces. It needs root to create both; CAGE_REQUIRE_REAL_PEER_TEST=1
# turns a missing prerequisite into a failure, so CI cannot skip it silently.
def _cgroup2_mount():
    try:
        for line in Path('/proc/self/mountinfo').read_text().splitlines():
            fields = line.split(' - ', 1)
            if len(fields) == 2 and fields[1].split()[0] == 'cgroup2':
                return Path(fields[0].split()[4])
    except OSError:
        pass
    return None


def _real_peer_prerequisites():
    if sys.platform != 'linux' or not hasattr(socket, 'SO_PEERCRED'):
        return 'requires Linux SO_PEERCRED'
    if os.geteuid() != 0:
        return 'requires root to create cgroups and network namespaces'
    for tool in ('setpriv', 'unshare', 'nsenter'):
        if not shutil.which(tool):
            return 'requires ' + tool
    mount = _cgroup2_mount()
    if mount is None:
        return 'requires a cgroup2 hierarchy'
    probe = mount / ('desktop-files-probe-%d' % os.getpid())
    try:
        probe.mkdir()
        probe.rmdir()
    except OSError as error:
        return 'cannot create cgroups: %s' % error
    if subprocess.run(['unshare', '-n', 'true'], capture_output=True).returncode:
        return 'cannot create network namespaces'
    return None


_REAL_PEER_SKIP = _real_peer_prerequisites()
if _REAL_PEER_SKIP and os.environ.get('CAGE_REQUIRE_REAL_PEER_TEST') == '1':
    raise SystemExit('real peer test required but unavailable: ' + _REAL_PEER_SKIP)

_BROKER = """
import importlib.util, json, os, sys
spec = importlib.util.spec_from_file_location('desktop_files', sys.argv[1])
files = importlib.util.module_from_spec(spec)
spec.loader.exec_module(files)
broker = files.Broker(sys.argv[3])
server = files.FileServer(sys.argv[2], files.Handler)
server.require_cgroup = True
server.own_cgroup = files.read_cgroup('self')
os.chmod(sys.argv[2], 0o600)
server.broker = broker
key = broker.start('chooser')['id']
print(json.dumps({'id': key, 'cgroup': server.own_cgroup}), flush=True)
server.serve_forever()
"""

_PEER = """
import http.client, json, socket, sys
class Conn(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(5)
        self.sock.connect(sys.argv[1])
def call(method, path, body=None):
    conn = Conn('localhost')
    try:
        conn.request(method, path, body, {'Content-Length': str(len(body or b''))})
        response = conn.getresponse()
        return [response.status, response.read().decode()]
    except (OSError, http.client.HTTPException) as error:
        return ['refused', type(error).__name__]
    finally:
        conn.close()
result = {'requests': call('GET', '/requests')}
if sys.argv[2]:
    result['upload'] = call('POST', '/upload?id=' + sys.argv[2] + '&name=planted.txt', b'FROM-BOB')
print(json.dumps(result))
"""


@unittest.skipIf(_REAL_PEER_SKIP, _REAL_PEER_SKIP or '')
class RealKernelPeerTests(unittest.TestCase):
    """alice-test's Desktop broker against same-user peers placed by the kernel."""

    uid = 65534

    def setUp(self):
        self.temp = Path(tempfile.mkdtemp(prefix='desktop-files-peer-'))
        self.addCleanup(shutil.rmtree, self.temp, True)
        os.chmod(self.temp, 0o755)
        shutil.copy(Path(__file__).with_name('desktop-files.py'), self.temp / 'desktop-files.py')
        (self.temp / 'broker.py').write_text(_BROKER)
        (self.temp / 'peer.py').write_text(_PEER)
        self.runtime = self.temp / 'desktop-alice-test'
        self.runtime.mkdir()
        os.chown(self.runtime, self.uid, self.uid)
        self.sock = self.runtime / 'files.sock'
        self.uploads = self.runtime / 'uploads'
        self.cgroups = _cgroup2_mount() / ('desktop-files-test-%d' % os.getpid())
        self.addCleanup(self.remove_cgroups)
        broker = self.spawn('system.slice/desktop-alice-test.service', ['unshare', '-n'], True,
                            [str(self.temp / 'broker.py'), str(self.temp / 'desktop-files.py'),
                             str(self.sock), str(self.uploads)], stdout=subprocess.PIPE)
        self.broker = broker
        self.addCleanup(self.stop_broker)
        line = broker.stdout.readline()
        self.assertTrue(line, 'the broker did not start')
        started = json.loads(line)
        self.key = started['id']
        self.assertTrue(started['cgroup'].endswith('/system.slice/desktop-alice-test.service'), started)

    def remove_cgroups(self):
        for path in sorted(self.cgroups.rglob('*'), key=lambda p: len(p.parts), reverse=True) + [self.cgroups]:
            if path.is_dir():
                try:
                    path.rmdir()
                except OSError:
                    pass

    def stop_broker(self):
        self.broker.kill()
        self.broker.wait()
        self.broker.stdout.close()

    def spawn(self, cgroup, namespace, no_new_privs, args, **options):
        group = self.cgroups / cgroup
        group.mkdir(parents=True, exist_ok=True)
        drop = ['setpriv', '--reuid=%d' % self.uid, '--regid=%d' % self.uid, '--clear-groups']
        if no_new_privs:
            drop.append('--no-new-privs')
        command = ['sh', '-c', 'echo $$ > "$0" && exec "$@"', str(group / 'cgroup.procs')]
        return subprocess.Popen(command + namespace + drop + [sys.executable, '-I'] + args, **options)

    def peer(self, cgroup, namespace, no_new_privs, upload=False):
        process = self.spawn(cgroup, namespace, no_new_privs,
                             [str(self.temp / 'peer.py'), str(self.sock), self.key if upload else ''],
                             stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        out, err = process.communicate(timeout=30)
        self.assertEqual(process.returncode, 0, err.decode())
        return json.loads(out)

    def own_netns(self):
        return ['nsenter', '--net=/proc/%d/ns/net' % self.broker.pid]

    def assertAccepted(self, result):
        self.assertEqual(result['requests'][0], 200, result)
        self.assertIn(self.key, result['requests'][1])

    def assertRefused(self, result):
        for name, outcome in result.items():
            self.assertEqual(outcome[0], 'refused', (name, result))

    def test_terminal_of_another_account_is_refused(self):
        # bob-test's terminal: an SSH session scope like the host controller,
        # in bob-test's own network namespace, with no_new_privs set.
        result = self.peer('user.slice/user-1000.slice/session-9.scope', ['unshare', '-n'], True, upload=True)
        self.assertRefused(result)
        self.assertFalse(self.uploads.exists() and any(self.uploads.rglob('planted.txt')))

    def test_host_controller_and_own_desktop_are_accepted(self):
        self.assertAccepted(self.peer('user.slice/user-1000.slice/session-7.scope', [], False))
        self.assertAccepted(self.peer('system.slice/desktop-alice-test.service/app', self.own_netns(), True))
        self.assertAccepted(self.peer('system.slice/desktop-operation.service', [], False))
        result = self.peer('user.slice/user-1000.slice/session-7.scope', [], False, upload=True)
        self.assertEqual(result['upload'][0], 200, result)
        self.assertEqual([p.name for p in self.uploads.rglob('planted.txt')], ['planted.txt'])

    def test_other_desktops_and_user_manager_are_refused(self):
        for cgroup, namespace, confined in [
                ('system.slice/desktop-bob-test.service', ['unshare', '-n'], True),
                ('system.slice/desktop-session.service', [], True),
                ('system.slice/cage-claude-desktop.service', [], True),
                ('user.slice/user-1000.slice/user@1000.service/app.slice/run-u5.service', [], False)]:
            self.assertRefused(self.peer(cgroup, namespace, confined, upload=True))
        self.assertFalse(self.uploads.exists() and any(self.uploads.rglob('planted.txt')))


if __name__ == '__main__':
    unittest.main()
