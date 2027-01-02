"""Local comparisons for a user-declared exit. No location service or settings writes."""

from datetime import datetime, timezone
import locale
import platform
import re
import subprocess
from typing import NamedTuple
from zoneinfo import ZoneInfo

import haven_guard
import taipei_time


class Rule(NamedTuple):
    country: str
    city: str
    zone: str
    windows: str
    minutes: int
    languages: tuple[str, ...]
    seasonal: bool = False

    @property
    def label(self):
        return f"{self.country} · {self.city}"


# Languages are preference examples, never a claim about nationality or location.
RULES = (
    Rule("TW", "台北", "Asia/Taipei", "Taipei Standard Time", 480, ("zh",)),
    Rule("SG", "新加坡", "Asia/Singapore", "Singapore Standard Time", 480, ("en", "zh", "ms", "ta")),
    Rule("MO", "澳门", "Asia/Macau", "China Standard Time", 480, ("zh", "yue", "pt")),
    Rule("HK", "香港", "Asia/Hong_Kong", "China Standard Time", 480, ("zh", "yue", "en")),
    Rule("JP", "东京", "Asia/Tokyo", "Tokyo Standard Time", 540, ("ja",)),
    Rule("KR", "首尔", "Asia/Seoul", "Korea Standard Time", 540, ("ko",)),
    Rule("GB", "伦敦", "Europe/London", "GMT Standard Time", 0, ("en",), True),
    Rule("US", "纽约", "America/New_York", "Eastern Standard Time", -300, ("en", "es"), True),
    Rule("US", "芝加哥", "America/Chicago", "Central Standard Time", -360, ("en", "es"), True),
    Rule("US", "丹佛", "America/Denver", "Mountain Standard Time", -420, ("en", "es"), True),
    Rule("US", "洛杉矶", "America/Los_Angeles", "Pacific Standard Time", -480, ("en", "es"), True),
)


def select(country, city=""):
    matches = [r for r in RULES if r.country == country.strip().upper() and
               (not city.strip() or r.city == city.strip())]
    if len(matches) != 1:
        raise ValueError("请选择已列出的地区。多个时区时请明确城市。")
    return matches[0]


def check_zone(rule, *, now=None):
    """Compare both identity and offset. Windows uses its native DST rules."""
    if rule == RULES[0]:
        return taipei_time.check()
    try:
        system = platform.system()
        name, minutes, auto = taipei_time.system_zone(system, seasonal=rule.seasonal)
        if system == "Windows":
            # Windows may have no IANA data. system_zone requires active dynamic
            # rules for seasonal zones. All seasonal presets shift by one hour.
            offsets = (rule.minutes, rule.minutes + 60) if rule.seasonal else (rule.minutes,)
            matches = name == rule.windows and minutes in offsets and auto is False
        else:
            instant = now or datetime.now(timezone.utc)
            expected = instant.astimezone(ZoneInfo(rule.zone)).utcoffset()
            matches = name == rule.zone and minutes * 60 == expected.total_seconds() and auto is not True
    except (OSError, ValueError, KeyError, RuntimeError, OverflowError, subprocess.SubprocessError):
        return {"matched": False, "message": "无法核实时区，请检查系统设置和时区数据。"}
    message = "系统时区与偏移相符。" if matches else "请核对时区名称、当前偏移和自动时区设置。"
    if auto is True:
        message += "自动时区仍开启。"
    elif auto is None:
        message += "自动时区开关待核实。"
    return {"matched": matches, "message": message}


def read_locale():
    if platform.system() == "Windows":
        import ctypes
        buf = ctypes.create_unicode_buffer(85)
        if ctypes.WinDLL("kernel32.dll", winmode=0x800).GetUserDefaultLocaleName(buf, len(buf)):
            return buf.value
        return None
    return locale.getlocale()[0]


def review(rule, *, zone=None):
    try:
        raw = (read_locale() or "").partition(".")[0].replace("_", "-")
    except (OSError, ValueError, TypeError):
        raw = ""
    language = "语言待核实"
    if re.fullmatch(r"[a-zA-Z]{2,3}(?:-[a-zA-Z]{4})?(?:-[a-zA-Z]{2}|-[0-9]{3})?", raw):
        language = "语言相符" if raw.split("-")[0].lower() in rule.languages else "语言不同"
    return "\n".join((
        f"出口参考  ·  {rule.label}    {rule.zone}    Windows 使用 {rule.windows}",
        (zone or check_zone(rule))["message"],
        f"本机区域格式  ·  {language}。对照语言为 {'、'.join(rule.languages)}。",
        "这里只比较区域格式的语言部分。多语言很常见，差异不会阻止联网。",
        "浏览器可能使用另一种语言，可打开「浏览器隐私」单独查看。",
        "",
        "地区由你指定。本次未联网定位，未改变系统设置。要核对实际测试出口，请打开「单出口保护」。",
        "手动保护只接受指定时区和单个预期 IPv4。开机服务仍固定台北。",
    ))


class RegionalGuard(haven_guard.Guard):
    """A selection is immutable for the lifetime of this manual listener."""

    def __init__(self, rule, **options):
        if not isinstance(rule, Rule) or rule not in RULES:
            raise ValueError("无效的地区规则。")
        super().__init__(**options)
        self.rule = rule
        self.zone_label = rule.city

    def _check_zone(self):
        return check_zone(self.rule)


def main(argv=None):
    import argparse
    from config_snapshot import tolerate_unencodable_output

    tolerate_unencodable_output()
    parser = argparse.ArgumentParser(description="按自报出口离线核对系统时区与语言。", allow_abbrev=False)
    parser.add_argument("--country", required=True, help="地区代码，如 SG 或 US")
    parser.add_argument("--city", default="", help="多时区需指定城市，如 纽约、芝加哥、丹佛、洛杉矶")
    args = parser.parse_args(argv)
    try:
        rule = select(args.country, args.city)
    except ValueError as exc:
        parser.error(str(exc))
    zone = check_zone(rule)
    print(review(rule, zone=zone))
    return 0 if zone["matched"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
