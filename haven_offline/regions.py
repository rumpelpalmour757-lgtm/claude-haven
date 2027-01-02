"""Compare a manually selected region with local settings, without network access."""

from datetime import datetime, timezone
from dataclasses import asdict, dataclass
import locale
from pathlib import Path
import platform
import re
import subprocess
from zoneinfo import ZoneInfo


@dataclass(frozen=True)
class Region:
    country: str
    city: str
    zone: str
    windows: str
    languages: tuple[str, ...]
    fixed_minutes: int | None = 480


# The language examples are advisory. A shared Windows key cannot identify a city.
REGIONS = (
    Region("TW", "台北", "Asia/Taipei", "Taipei Standard Time", ("zh",)),
    Region("SG", "新加坡", "Asia/Singapore", "Singapore Standard Time", ("en", "zh", "ms", "ta")),
    Region("MO", "澳门", "Asia/Macau", "China Standard Time", ("zh", "yue", "pt")),
    Region("HK", "香港", "Asia/Hong_Kong", "China Standard Time", ("zh", "yue", "en")),
    Region("JP", "东京", "Asia/Tokyo", "Tokyo Standard Time", ("ja",), 540),
    Region("KR", "首尔", "Asia/Seoul", "Korea Standard Time", ("ko",), 540),
    Region("GB", "伦敦", "Europe/London", "GMT Standard Time", ("en",), None),
    Region("US", "纽约", "America/New_York", "Eastern Standard Time", ("en", "es"), None),
    Region("US", "芝加哥", "America/Chicago", "Central Standard Time", ("en", "es"), None),
    Region("US", "丹佛", "America/Denver", "Mountain Standard Time", ("en", "es"), None),
    Region("US", "洛杉矶", "America/Los_Angeles", "Pacific Standard Time", ("en", "es"), None),
)


def select(country="", city=""):
    """Reject ambiguous choices. Never infer a city from an IP or the first match."""
    code = country.strip().upper()
    name = city.strip().casefold().replace(" ", "_")
    matches = [r for r in REGIONS if (not code or code == r.country) and
               (not name or name in {r.city, r.zone.casefold(), r.zone.split("/")[-1].casefold()})]
    if not (code or name) or len(matches) != 1:
        raise ValueError("请用 regions 查看支持的地区。美国需指定城市，国家与城市要一致。")
    return matches[0]


def catalog():
    return [asdict(r) for r in REGIONS]


def _windows():
    import ctypes
    import winreg

    class NativeZone(ctypes.Structure):
        _fields_ = [
            ("bias", ctypes.c_long), ("standard", ctypes.c_wchar * 32),
            ("standard_date", ctypes.c_ushort * 8), ("standard_bias", ctypes.c_long),
            ("daylight", ctypes.c_wchar * 32), ("daylight_date", ctypes.c_ushort * 8),
            ("daylight_bias", ctypes.c_long), ("key", ctypes.c_wchar * 128),
            ("disabled", ctypes.c_ubyte),
        ]

    zone = NativeZone()
    mode = ctypes.WinDLL("kernel32.dll", winmode=0x800).GetDynamicTimeZoneInformation(ctypes.byref(zone))
    if mode not in (0, 1, 2) or not zone.key:
        raise OSError
    offset = -(zone.bias + (0, zone.standard_bias, zone.daylight_bias)[mode])
    automatic = None
    try:
        with winreg.OpenKey(winreg.HKEY_LOCAL_MACHINE, r"SYSTEM\CurrentControlSet\Services\tzautoupdate") as key:
            start, kind = winreg.QueryValueEx(key, "Start")
        if kind == winreg.REG_DWORD and start in (2, 3, 4):
            automatic = start != 4
    except OSError:
        pass
    return zone.key, offset, automatic, bool(zone.disabled)


def _run(*args):
    # Use absolute paths and discard the calling shell's timezone override.
    return subprocess.run(args, env={"LC_ALL": "C", "PATH": "/usr/bin:/bin"},
                          stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                          timeout=4, check=True, text=True, encoding="utf-8").stdout.strip()


def _unix_zone(system):
    try:
        link = Path("/etc/localtime").readlink()
        if link.is_absolute():
            for directory in ("/usr/share/zoneinfo", "/var/db/timezone/zoneinfo",
                              "/private/var/db/timezone/zoneinfo"):
                base = Path(directory)
                if link.is_relative_to(base):
                    name = link.relative_to(base)
                    if ".." not in name.parts and link.is_file() and link.resolve() == base.resolve() / name:
                        return name.as_posix()
    except OSError:
        pass
    if system == "Darwin":
        key, _, value = _run("/usr/sbin/systemsetup", "-gettimezone").partition(":")
        return value.strip() if key == "Time Zone" else ""
    return _run("/usr/bin/timedatectl", "--no-ask-password", "show", "--property=Timezone", "--value")


def _read_zone(system):
    if system == "Windows":
        return _windows()
    if system not in ("Linux", "Darwin"):
        raise OSError
    key = _unix_zone(system)
    raw = _run("/bin/date", "+%z")
    if not key or not re.fullmatch(r"[+-]\d\d[0-5]\d", raw):
        raise OSError
    minutes = (int(raw[1:3]) * 60 + int(raw[-2:])) * (-1 if raw[0] == "-" else 1)
    automatic = None
    if system == "Darwin":
        try:
            value = _run("/usr/bin/defaults", "read", "/Library/Preferences/com.apple.timezone.auto", "Active")
            automatic = {"1": True, "0": False}.get(value)
        except (OSError, ValueError, subprocess.SubprocessError):
            pass
    return key, minutes, automatic, False


def _language(system):
    if system == "Windows":
        import ctypes
        buf = ctypes.create_unicode_buffer(85)
        if not ctypes.WinDLL("kernel32.dll", winmode=0x800).GetUserDefaultLocaleName(buf, len(buf)):
            return ""
        tag = buf.value
    else:
        tag = locale.getlocale()[0] or ""
    tag = tag.partition(".")[0].replace("_", "-")
    if re.fullmatch(r"[a-zA-Z]{2,3}(?:-[a-zA-Z]{4})?(?:-[a-zA-Z]{2}|-[0-9]{3})?", tag):
        return tag.split("-")[0].lower()
    return ""


def _expected_minutes(rule, now):
    if rule.fixed_minutes is not None:
        return rule.fixed_minutes
    try:
        utc = now or datetime.now(timezone.utc)
        if utc.tzinfo is None:
            return None
        return int(utc.astimezone(ZoneInfo(rule.zone)).utcoffset().total_seconds() // 60)
    except (KeyError, ValueError, OSError, OverflowError):
        return None


def review(country="", city="", *, now=None):
    rule = select(country, city)
    system = platform.system()
    expected = _expected_minutes(rule, now)
    result = {"country": rule.country, "city": rule.city, "zone": rule.zone,
              "reference_languages": list(rule.languages), "zone_status": "unknown",
              "auto": "unknown", "language_status": "unknown", "notes": []}
    notes = result["notes"]
    try:
        key, minutes, auto, disabled = _read_zone(system)
        result["auto"] = {True: "on", False: "off", None: "unknown"}[auto]
        name_ok = key == (rule.windows if system == "Windows" else rule.zone)
        if not name_ok or (expected is not None and minutes != expected):
            result["zone_status"] = "different"
        elif disabled and rule.fixed_minutes is None:
            result["zone_status"] = "different"
            notes.append("参考城市使用夏令时，系统已关闭季节切换。")
        elif expected is not None:
            result["zone_status"] = "match"
        if system == "Windows" and rule.country in ("MO", "HK"):
            notes.append("Windows 多个地区共用这个时区，无法据此确认城市。")
    except (AttributeError, ImportError, RuntimeError, OSError, ValueError, subprocess.SubprocessError):
        notes.append("未能读取系统时区设置。")
    if expected is None:
        notes.append("无法获得该城市当前的夏令时偏移，请核对时区数据库。")
    try:
        language = _language(system)
        if language:
            result["language_status"] = "match" if language in rule.languages else "different"
    except (AttributeError, ImportError, OSError, ValueError, locale.Error):
        pass
    if result["auto"] == "on":
        notes.append("自动时区已开启，当前时区可能变化。")
    return result


def format_report(result):
    labels = {"unknown": "待核实", "match": "相符", "different": "不同", "on": "开启", "off": "关闭"}
    return "\n".join([
        f"参考地区  {result['country']} · {result['city']}  {result['zone']}",
        f"时区名称和偏移  {labels[result['zone_status']]}    自动时区  {labels[result['auto']]}",
        f"区域语言  {labels[result['language_status']]}    参考语言  {'、'.join(result['reference_languages'])}",
        *result["notes"],
        "地区由你指定，未查询出口 IP。语言只作参考。未更改设置或网络保护。",
    ])
