"""Build the three offline Windows launchers around the exact frozen payload."""
import ctypes
import hashlib
import os
from pathlib import Path
import stat
import subprocess
import sys
import tempfile


def inventory(root):
    def scan(directory):
        for item in sorted(directory.iterdir()):
            info = item.lstat()
            if info.st_file_attributes & stat.FILE_ATTRIBUTE_REPARSE_POINT:
                raise ValueError("Links are not permitted")
            relative = str(item.relative_to(root))
            if stat.S_ISDIR(info.st_mode):
                yield f"-\t{relative}\n"
                yield from scan(item)
            elif stat.S_ISREG(info.st_mode) and info.st_nlink == 1:
                with item.open("rb") as stream:
                    yield f"{hashlib.file_digest(stream, 'sha256').hexdigest()}\t{relative}\n"
            else:
                raise ValueError("Expected a regular single-link file")

    if (root.resolve(strict=True) != root or set(root.iterdir()) != {root / "Claude Haven.exe", root / "_internal"}
            or not (root / "Claude Haven.exe").is_file() or not (root / "_internal").is_dir()):
        raise ValueError("Unexpected desktop layout")
    return "".join(scan(root))


def build(bundle):
    if (os.name != "nt" or os.environ.get("GITHUB_ACTIONS") != "true"
            or os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted"):
        raise RuntimeError("Build only on a hosted Windows runner")
    windows = ctypes.create_unicode_buffer(32768)
    if not 0 < ctypes.windll.kernel32.GetSystemWindowsDirectoryW(windows, len(windows)) < len(windows):
        raise OSError("Cannot locate Windows")
    compiler = Path(windows.value) / "Microsoft.NET/Framework64/v4.0.30319/csc.exe"
    source = Path(__file__).resolve().parent
    actions = {"INSTALL": "安装.exe", "GUARD": "专用保护.exe", "REMOVE": "卸载.exe"}
    if any(os.path.lexists(bundle / name) for name in actions.values()):
        raise FileExistsError("Existing launcher")
    with tempfile.TemporaryDirectory(dir=bundle.parent) as folder:
        work = Path(folder)
        (work / "inventory.tsv").write_bytes(inventory(bundle / "Claude Haven").encode())
        for action, name in actions.items():
            subprocess.run([
                compiler, "/nologo", "/target:winexe", "/platform:x64", "/optimize+", "/codepage:65001",
                "/reference:System.Windows.Forms.dll,System.Management.dll,System.Web.Extensions.dll,Microsoft.CSharp.dll",
                "/resource:inventory.tsv,HavenPayload", "/win32manifest:" + str(source / "setup.manifest"),
                "/define:" + action, "/out:" + name, source / "Setup.cs",
            ], cwd=work, check=True, timeout=60)
        for name in actions.values():
            (work / name).rename(bundle / name)


if __name__ == "__main__":
    build(Path(sys.argv[1]).absolute())
