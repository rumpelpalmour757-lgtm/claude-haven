"""Installation boundaries; these tests never install a job or touch host settings."""
import io
import plistlib
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import haven_service as service


class Service(unittest.TestCase):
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

    def test_windows_installer_uses_system_tools_and_native_profile_directories(self):
        with patch.object(service, "_run") as run, patch.object(service, "_system", return_value=Path("/system")), \
                patch.object(service, "_known", side_effect=lambda code: Path("/known") / str(code)):
            service._task(Path("/python"), Path("/install"), True)
        env = run.call_args.kwargs["env"]
        self.assertEqual(env["USERPROFILE"], str(Path("/known/40")))
        self.assertEqual(env["TEMP"], str(Path("/known/28/Temp")))
        self.assertEqual(env["ProgramData"], str(Path("/known/35")))
        self.assertEqual(env["PSModulePath"], str(Path("/system/WindowsPowerShell/v1.0/Modules")))
        self.assertNotIn("PYTHONPATH", env)
        self.assertNotIn("HTTP_PROXY", env)
        self.assertNotIn("SYSTEM ", run.call_args.args[-1])
        self.assertIn("S-1-5-19", run.call_args.args[-1])
