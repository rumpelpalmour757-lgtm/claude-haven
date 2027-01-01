"""No installed apps or operating-system accounts required."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch, Mock

import protected_apps as apps


class Discovery(unittest.TestCase):
    def test_dispatches_to_account_verifier_without_unsupported_fallback(self):
        win, mac = Mock(), Mock()
        with patch.dict("sys.modules", windows_haven=win, macos_haven=mac):
            self.assertIs(apps._verified("Windows"), win.check.return_value)
            self.assertIs(apps._verified("Darwin"), mac.check.return_value)
            self.assertFalse(apps._verified("Linux"))
        win.check.assert_called_once_with()
        mac.check.assert_called_once_with()

    @unittest.skipUnless(os.name == "nt", "Native Windows folder lookup")
    def test_real_windows_discovery_no_launch(self):
        with patch.object(apps, "_program", return_value=None), patch.object(apps.subprocess, "run") as shell:
            home, _, env = apps._windows("cli")
            shell.assert_not_called()
        self.assertTrue(home.is_dir())
        self.assertEqual(env["USERPROFILE"], str(home))
        self.assertNotIn("HAVEN_KIND", env)
        self.assertNotIn("NO_PROXY", env)

    @unittest.skipUnless(os.name == "nt", "Native Windows GUI inventory")
    def test_real_windows_gui_discovery_no_launch(self):
        for kind in ("browser", "desktop"):
            with self.subTest(kind=kind), patch.object(apps, "_program", return_value=None) as resolve:
                with patch.object(apps.subprocess, "run", side_effect=AssertionError("shell discovery")):
                    home, _, env = apps._windows(kind)
                self.assertEqual(str(home), env["USERPROFILE"])
                self.assertTrue(Path(env["LOCALAPPDATA"]).is_dir())
                self.assertTrue(Path(env["ProgramFiles"]).is_dir())
                self.assertEqual(resolve.call_args.args[:3], ("Windows", home, kind))
                paths = resolve.call_args.args[3]
                self.assertTrue(all(p.is_absolute() for p in paths))
                if kind == "browser":
                    self.assertIn(Path(env["LOCALAPPDATA"]), paths)
                else:
                    self.assertLessEqual(len(paths), 1)

    @unittest.skipUnless(os.name == "posix", "POSIX account lookup")
    def test_mac_uses_profile_from_account_not_inherited_variables(self):
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp).resolve()
            account = Mock(pw_dir=str(home), pw_uid=507, pw_name="havenprotected", pw_shell="/bin/zsh")
            with patch("pwd.getpwuid", return_value=account), patch.dict(os.environ, {"HOME": "other"}), \
                    patch.object(apps, "_program", return_value=None), patch.object(apps, "_fresh_mac") as fresh:
                found, _, env = apps._locate("Darwin", "desktop")
            self.assertEqual(found, home)
            self.assertEqual(env["USER"], "havenprotected")
            fresh.assert_called_once_with("desktop", 507)


class ProtectedApps(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.home = Path(temp.name).resolve() / "测试 account"
        self.home.mkdir()
        self.program = self.home / "client"
        self.program.touch()
        self.program.chmod(0o755)
        self.spawn = self.stub("subprocess.Popen")
        self.check = self.stub("_verified", return_value=True)

    def stub(self, name, **kwargs):
        stub = patch("protected_apps." + name, **kwargs)
        self.addCleanup(stub.stop)
        return stub.start()

    def test_no_unverified_launch_or_arbitrary_command(self):
        for value in (False, None, 1, "yes"):
            self.check.return_value = value
            for kind in ("desktop", "browser", "cli"):
                with self.assertRaises(apps.LaunchError):
                    apps.launch(kind)
        self.check.return_value = True
        for name in ("browser --proxy=other", "terminal", self.program, None, []):
            with self.assertRaises(apps.LaunchError):
                apps.launch(name)
        self.spawn.assert_not_called()

    def test_packaged_windows_cli_gets_a_console_without_changing_gui_apps(self):
        self.stub("_locate", return_value=(self.home, self.program, {"PATH": "system"}))
        with patch("sys.frozen", True, create=True), patch.object(apps.platform, "system", return_value="Windows"), \
                patch.object(subprocess, "CREATE_NEW_CONSOLE", 16, create=True):
            apps.launch("cli")
            self.assertEqual(self.spawn.call_args.kwargs.get("creationflags"), 16)
            apps.launch("desktop")
            self.assertFalse(self.spawn.call_args.kwargs.get("creationflags"))

    def test_packaged_mac_cli_opens_only_the_bundled_terminal_entry_then_rechecks(self):
        self.stub("_locate", return_value=(self.home, self.program, {"PATH": "system"}))
        with patch("sys.frozen", True, create=True), patch.object(apps.platform, "system", return_value="Darwin"), \
                patch.object(os, "isatty", side_effect=[False, True]):
            apps.launch("cli")
            self.assertEqual(self.spawn.call_args.args[0], [
                "/usr/bin/open", "-b", "com.apple.Terminal",
                "/Applications/Claude Haven.app/Contents/Resources/Claude-Code.command"])
            self.assertFalse(self.spawn.call_args.kwargs["shell"])
            apps.launch("cli")
            self.assertEqual(self.spawn.call_args.args[0], [str(self.program)])
            self.assertEqual(self.check.call_count, 2)

    def test_only_selected_child_gets_fixed_settings(self):
        self.stub("_locate", return_value=(self.home, self.program, {"PATH": "system"}))
        env = {"TZ": "other", "HTTP_PROXY": "foreign", "No_Proxy": "*", "https_proxy": "inherited",
               "ALL_PROXY": "inherited", "CLAUDE_CONFIG_DIR": "other-home", "NODE_OPTIONS": "inherited"}
        with patch.dict(os.environ, env):
            before = dict(os.environ)
            for system in ("Windows", "Darwin"):
                for kind in ("desktop", "browser", "cli"):
                    with self.subTest(system=system, kind=kind), patch.object(apps.platform, "system", return_value=system):
                        self.assertIs(apps.launch(kind), self.spawn.return_value)
                        args = self.spawn.call_args.args[0]
                        opts = self.spawn.call_args.kwargs
                        child = opts["env"]
                        self.assertFalse(opts["shell"])
                        self.assertTrue(opts["close_fds"])
                        self.assertEqual(args[0], str(self.program))
                        self.assertEqual(child["TZ"], "Asia/Taipei")
                        self.assertEqual(child["HOME"], str(self.home))
                        self.assertEqual(child["HTTP_PROXY"], "http://127.0.0.1:17991")
                        self.assertEqual(child["HTTPS_PROXY"], child["HTTP_PROXY"])
                        if system == "Darwin":
                            self.assertEqual(child["https_proxy"], child["HTTPS_PROXY"])
                            self.assertEqual(child["http_proxy"], child["HTTP_PROXY"])
                        self.assertFalse(set(map(str.casefold, child)) &
                                         {"no_proxy", "all_proxy", "claude_config_dir", "node_options"})
                        if kind == "cli":
                            self.assertEqual(len(args), 1)
                        else:
                            self.assertIn("--proxy-server=" + child["HTTPS_PROXY"], args)
                            self.assertIn("--proxy-bypass-list=<-loopback>", args)
                            self.assertIn("--disable-quic", args)
                            self.assertIn("--force-webrtc-ip-handling-policy=disable_non_proxied_udp", args)
                            self.assertFalse(any("direct://" in arg.lower() for arg in args))
                            if kind == "browser":
                                self.assertIn("--user-data-dir=" + str(self.home / ".claude-haven" / "Chrome"), args)
                                self.assertIn("--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", args)
                                self.assertEqual(args[-1], "https://claude.ai/")
                            else:
                                self.assertFalse(any(arg.startswith(("--host-resolver", "--user-data-dir")) for arg in args))
                        self.assertEqual(dict(os.environ), before)

    def test_unknown_environment_or_start_failure_never_retries_or_discloses_path(self):
        locate = self.stub("_locate")
        locate.side_effect = [OSError("private path"), subprocess.TimeoutExpired("private path", 3),
                              (self.home, self.program, {})]
        self.spawn.side_effect = OSError("private path")
        with patch.object(apps.platform, "system", return_value="Windows"):
            for _ in range(3):
                with self.assertRaises(apps.LaunchError) as error:
                    apps.launch("browser")
                self.assertNotIn("private path", str(error.exception))
        self.spawn.assert_called_once()

    def test_native_client_location_is_fixed_and_profile_must_be_a_real_directory(self):
        with self.assertRaises(apps.LaunchError):
            apps._program("Darwin", self.home, "cli", [])
        launcher = self.home / ".local/bin/claude"
        launcher.parent.mkdir(parents=True)
        native = self.home / ".local/share/claude/versions/1.2.3"
        native.parent.mkdir(parents=True)
        native.touch()
        native.chmod(0o755)
        try:
            launcher.symlink_to(native)
        except OSError:
            self.skipTest("No symlink privilege")
        self.assertEqual(apps._program("Darwin", self.home, "cli", []), native)
        launcher.unlink()
        launcher.symlink_to(self.program)
        with self.assertRaises(apps.LaunchError):
            apps._program("Darwin", self.home, "cli", [])
        (self.home / ".claude-haven").symlink_to(self.home.parent, target_is_directory=True)
        self.stub("_locate", return_value=(self.home, self.program, {}))
        with patch.object(apps.platform, "system", return_value="Darwin"), self.assertRaises(apps.LaunchError):
            apps.launch("browser")
        self.assertFalse((self.home.parent / "Chrome").exists())
        self.spawn.assert_not_called()

    def test_native_windows_paths_and_msix(self):
        program_files = self.home / "Program Files"
        package = program_files / "WindowsApps" / "Claude_example"
        for kind, paths, executable in [
            ("browser", [program_files], program_files / "Google/Chrome/Application/chrome.exe"),
            ("desktop", [package], package / "app/Claude.exe"),
            ("cli", [], self.home / ".local/bin/claude.exe"),
        ]:
            with self.subTest(kind=kind):
                executable.parent.mkdir(parents=True, exist_ok=True)
                executable.touch()
                executable.chmod(0o755)
                self.assertEqual(apps._program("Windows", self.home, kind, paths), executable)

    def test_windows_discovery_rejects_busy_session_before_launch(self):
        cli = self.home / ".local/bin/claude.exe"
        for running in (None, self.program):
            with self.subTest(running=running), patch.object(apps, "_windows_images", return_value=[running]):
                with self.assertRaisesRegex(apps.LaunchError, "请先完全退出"):
                    apps._fresh_windows("desktop", self.home)
        with patch.object(apps, "_windows_images", return_value=[cli]):
            apps._fresh_windows("desktop", self.home)
            with self.assertRaisesRegex(apps.LaunchError, "请先完全退出"):
                apps._fresh_windows("browser", self.home)
        self.spawn.assert_not_called()

    def test_appx_query_never_invokes_a_shell_or_uses_unregistered_directories(self):
        root = self.home / "Packages"
        root.mkdir()
        for folder in ("Claude_abc1234567890", "NotClaude_abc1234567890", "Claude_malformed", "Claude"):
            (root / folder).mkdir()
        with patch.object(apps.subprocess, "run", side_effect=AssertionError("unexpected shell")), \
                patch.object(apps, "_registered_packages", return_value=[]) as query:
            self.assertEqual(apps._appx(self.home), [])
            families = {entry.args[0] for entry in query.call_args_list}
            self.assertEqual(families, {"Claude_abc1234567890", "Claude_pzs8sxrjxfjjc",
                                        "AnthropicPBC.Claude_fnn82j28hfe8t"})
            query.side_effect = lambda family: [self.home] if family == "Claude_abc1234567890" else []
            self.assertEqual(apps._appx(self.home), [self.home])
            for bad in ([Path("relative")], [self.home, self.home]):
                query.side_effect = lambda family: bad
                with self.assertRaises(apps.LaunchError):
                    apps._appx(self.home)
            query.side_effect = OSError
            with self.assertRaises(OSError):
                apps._appx(self.home)
        self.spawn.assert_not_called()

    def test_previous_gui_or_unknown_inventory_blocks_launch(self):
        for status in (0, 2):
            with patch("protected_apps.subprocess.run", return_value=subprocess.CompletedProcess([], status)):
                with self.assertRaises(apps.LaunchError):
                    apps._fresh_mac("browser", 507)
        with patch("protected_apps.subprocess.run", return_value=subprocess.CompletedProcess([], 1)) as run:
            apps._fresh_mac("desktop", 507)
            self.assertIn("507", run.call_args.args[0])
            self.assertIn("Claude", run.call_args.args[0])
        self.spawn.assert_not_called()


if __name__ == "__main__":
    unittest.main()
