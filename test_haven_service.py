"""Installation boundaries; these tests never install a job or touch host settings."""
import asyncio
import io
import plistlib
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import haven_service as service


class MacParentTests(unittest.TestCase):
    def test_silent_system_ends_the_parent_so_launchd_restarts_it(self):
        release = service.threading.Event()
        self.addCleanup(release.set)
        self.assertIs(service._answer(lambda: True, 5), True)
        with self.assertRaises(OSError):
            service._answer(lambda: release.wait(30), .1)

    def test_a_failing_query_ends_the_parent_at_once(self):
        begin = service.time.monotonic()
        with self.assertRaises(ZeroDivisionError):
            service._answer(lambda: 1 / 0, 30)
        self.assertLess(service.time.monotonic() - begin, 5)


class Service(unittest.TestCase):
    def test_only_transient_windows_directory_handles_get_retried(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(service.time, "sleep") as pause:
            folder = Path(tmp)
            busy = PermissionError()
            busy.winerror = 32
            with patch.object(Path, "rmdir", side_effect=[busy, None]):
                service._clean(folder)
            pause.assert_called_once_with(.25)
            pause.reset_mock()
            (folder / "unrecognized").touch()
            with self.assertRaises(OSError):
                service._clean(folder)
            pause.assert_not_called()
            self.assertTrue((folder / "unrecognized").exists())

    def test_scheduled_listener_closes_on_uninstall_marker_and_propagates_failures(self):
        async def exercise(folder):
            stopped = asyncio.Event()
            async def serving(guard, check):
                try:
                    (folder / "remove.pending").touch()
                    await asyncio.Event().wait()
                finally:
                    stopped.set()
            with patch.object(service, "supervise", new=serving):
                await asyncio.wait_for(service._scheduled(folder, None, None), 4)
            self.assertTrue(stopped.is_set())
            (folder / "remove.pending").unlink()
            with patch.object(service, "supervise", side_effect=OSError):
                with self.assertRaises(OSError):
                    await service._scheduled(folder, None, None)
        with tempfile.TemporaryDirectory() as d:
            asyncio.run(exercise(Path(d)))

    def test_packaged_mac_start_must_confirm_listener_or_undo_its_registration(self):
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            job = folder / "test.plist"
            with patch.object(service, "PLIST", job), patch.object(service, "_frozen", return_value=True), \
                    patch.object(service, "_wait_listener", side_effect=TimeoutError) as wait, \
                    patch.object(service, "_run") as run:
                with self.assertRaises(TimeoutError):
                    service._mac_start(folder, Path("app"))
                wait.assert_called_once_with(folder)
                self.assertEqual([op.args[1] for op in run.call_args_list], ["bootstrap", "bootout"])
                self.assertFalse(job.exists())

    def test_invalid_input_never_stages_credentials_or_rules(self):
        with patch.object(service, "_stage") as writes:
            for port, ip in ((17991, "8.8.8.8"), (0, "8.8.8.8"), (443, "localhost"),
                             (65536, "8.8.8.8"), (10809, "192.168.1.1"), (True, "8.8.8.8")):
                with self.assertRaises(ValueError):
                    service.install(port, ip)
            writes.assert_not_called()

    def test_mac_job_has_no_config_in_arguments_and_is_isolated(self):
        job = plistlib.loads(service.mac_job(Path("/Library/Trusted Python/python3"), Path("/Library/Haven")))
        self.assertEqual(job["ProgramArguments"][1:4], ["-I", "-S", "-B"])
        self.assertEqual(job["ProgramArguments"][-1], "--supervise")
        self.assertTrue(job["KeepAlive"])
        self.assertNotIn("proxy", str(job).lower())

    def test_failed_verifier_never_publishes_approval(self):
        with patch.object(service, "platform_filter") as filt, patch.object(service, "fixed_taipei") as tz:
            for state in (None, 0, 1, "yes", False):
                filt.return_value.verify.return_value = state
                self.assertFalse(service.approved())
            filt.return_value.verify.return_value = True
            tz.side_effect = OSError
            self.assertFalse(service.approved())

    def test_no_overwrite_existing_service_directory(self):
        with tempfile.TemporaryDirectory() as d:
            folder = Path(d)
            (folder / "launch.key").write_bytes(b"existing")
            with patch.object(service, "home", return_value=folder):
                with self.assertRaises(FileExistsError):
                    service._stage(8080, "8.8.8.8", Path("/usr/bin/python3"))
            self.assertEqual((folder / "launch.key").read_bytes(), b"existing")

    def test_stale_supervisor_signal_cannot_reopen_the_listener(self):
        with patch.object(service.time, "monotonic", return_value=42):
            for raw in (b"", b"1\n", b"yes\n", b"1 12\n", b"1 200\n", b"0 42\n", b"1 nan\n"):
                self.assertFalse(service.read_approval(io.BytesIO(raw)))
            self.assertTrue(service.read_approval(io.BytesIO(b"1 41\n")))

    def test_windows_installer_uses_native_scheduler_not_powershell(self):
        from xml.etree import ElementTree as ET
        with tempfile.TemporaryDirectory() as d:
            folder = Path(d) / "Protected & Trusted"
            folder.mkdir()
            python = folder / "python.exe"
            xml = service.task_xml(python, folder)
            root = ET.fromstring(xml)
            self.assertEqual(root.findtext(".//{*}UserId"), "S-1-5-19")
            self.assertEqual(root.findtext(".//{*}RunLevel"), "LeastPrivilege")
            self.assertEqual(root.findtext(".//{*}ExecutionTimeLimit"), "PT0S")
            self.assertIsNotNone(root.find(".//{*}BootTrigger"))
            # A service that ended by itself is started again within a minute, without an end date.
            self.assertEqual(root.findtext(".//{*}TimeTrigger/{*}Repetition/{*}Interval"), "PT1M")
            self.assertIsNone(root.find(".//{*}TimeTrigger/{*}Repetition/{*}Duration"))
            self.assertEqual(root.findtext(".//{*}MultipleInstancesPolicy"), "IgnoreNew")
            self.assertTrue(service.task_matches(xml, python, folder))
            self.assertFalse(service.task_matches(xml, folder / "other.exe", folder))
            self.assertFalse(service.task_matches(xml, python, folder / "other"))
            with patch.object(service, "_scheduler", side_effect=[b"", xml, b""]) as scheduler, \
                    patch.object(service, "_wait_listener"):
                service._task(python, folder, True)
                calls = [item.args for item in scheduler.call_args_list]
                self.assertEqual([item[0] for item in calls], ["/Create", "/Query", "/Run"])
                self.assertNotIn("/F", calls[0])
                self.assertFalse(list(folder.iterdir()))
            # The task is disabled before it is ended, so no trigger can start it again in between.
            ending = ["/Change", "/End", "/Delete"]
            with patch.object(service, "_scheduler", return_value=xml) as scheduler:
                service._task(python, folder, False)
                self.assertEqual([item.args[0] for item in scheduler.call_args_list], ["/Query", *ending])
                self.assertEqual(scheduler.call_args_list[1].args, ("/Change", "/DISABLE"))
            with patch.object(service, "_scheduler", return_value=xml) as scheduler, \
                    patch.object(service, "_wait_listener", side_effect=OSError), self.assertRaises(OSError):
                service._task(python, folder, True)
            self.assertEqual([item.args[0] for item in scheduler.call_args_list],
                             ["/Create", "/Query", "/Run", *ending])
            with patch.object(service, "_scheduler", side_effect=FileExistsError) as scheduler:
                with self.assertRaises(FileExistsError):
                    service._task(python, folder, True)
                self.assertEqual(scheduler.call_count, 1)
            with patch.object(service, "_scheduler", return_value=xml) as scheduler:
                with self.assertRaises(PermissionError):
                    service._task(python, folder / "other", False)
                self.assertEqual(scheduler.call_count, 1)
            with patch.object(service, "_system", return_value=folder), \
                    patch.object(service.subprocess, "run") as call:
                service._scheduler("/Query", "/XML")
                self.assertEqual(call.call_args.args[0][0], folder / "schtasks.exe")
                self.assertEqual(call.call_args.kwargs["timeout"], 30)
                self.assertEqual(call.call_args.kwargs["cwd"], folder)
                self.assertNotIn("PYTHONPATH", call.call_args.kwargs["env"])
                self.assertNotIn("HTTP_PROXY", call.call_args.kwargs["env"])
