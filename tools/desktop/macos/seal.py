"""Bind the command files to the final signed .app during macOS packaging."""
from hashlib import sha256
from pathlib import Path
import re
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent


def main(dest):
    if sys.platform != "darwin":
        raise SystemExit("Use the macOS packaging runner.")
    installer = (HERE / "installer.pl").read_bytes()
    template = (HERE / "command.sh").read_bytes()
    # The unattended smoke test never opens the dialog. Compile the exact
    # interactive script on both architectures, without executing it.
    dialog, = re.findall(rb"<<'APPLESCRIPT'\n(.+?)\nAPPLESCRIPT\n", template, re.S)
    with tempfile.TemporaryDirectory() as folder:
        subprocess.run(["/usr/bin/osacompile", "-o", Path(folder) / "dialog.scpt"],
                       input=dialog, check=True, timeout=30)
    digest = subprocess.check_output(
        ["/usr/bin/perl", "-f", HERE / "installer.pl", "seal", dest / "Claude Haven.app"],
        cwd="/", env={"PATH": "/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL": "C"},
    ).strip()
    if not re.fullmatch(rb"[0-9a-f]{64}", digest) or installer.count(b"__APP_DIGEST__") != 1:
        raise SystemExit("Failed to bind the application manifest.")
    installer = installer.replace(b"__APP_DIGEST__", digest).rstrip(b"\n") + b"\n"
    template = template.replace(b"__INSTALLER_DIGEST__", sha256(installer).hexdigest().encode())
    files = {"installer.pl": installer, "说明.txt": (HERE / "说明.txt").read_bytes()}
    for name, action in [("Install", b"install"), ("Uninstall", b"uninstall"), ("SetupGuard", b"setup")]:
        files[name + ".command"] = template.replace(b"__ACTION__", action)
    for name, data in files.items():
        path = dest / name
        with path.open("xb") as stream:
            stream.write(data)
        path.chmod(0o755 if name.endswith(".command") else 0o644)


if __name__ == "__main__":
    main(Path(sys.argv[1]).resolve(strict=True))
