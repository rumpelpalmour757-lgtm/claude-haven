"""Entry point for explicitly requested local checks only."""

import argparse
import json
from pathlib import Path
import sys

from . import regions


class Parser(argparse.ArgumentParser):
    def error(self, message):
        # argparse's normal message can echo a sensitive file name or value.
        self.exit(2, "参数有误，请用 python -B -m haven_offline -h 查看用法。\n")


def _parser():
    cli = Parser(prog="python -B -m haven_offline", description="Haven 离线检查 · 不改网络、语言或时区。",
                 allow_abbrev=False)
    actions = cli.add_subparsers(dest="command", required=True)
    ls = actions.add_parser("regions", help="查看地区清单", allow_abbrev=False)
    region = actions.add_parser("region", help="核对本机时区和区域语言", allow_abbrev=False)
    region.add_argument("--country", default="", help="两位地区代码，例如 SG")
    region.add_argument("--city", default="", help="中文、英文或时区名称，例如 纽约、London、Asia/Taipei")
    audit = actions.add_parser("audit", help="按顺序逐包审计本地 ZIP 或 JSON", allow_abbrev=False)
    audit.add_argument("paths", type=Path, nargs="*", metavar="FILE", help="每个文件独立计算")
    audit.add_argument("--stdin", action="store_true", help="从标准输入按行读路径，避免写进命令历史")
    for action in (ls, region, audit):
        action.add_argument("--json", action="store_true", help="以 JSON 返回结果")
    return cli


def _print(value, machine):
    if machine:
        print(json.dumps(value, ensure_ascii=True, allow_nan=False))
    else:
        print(value)


def main(argv=None):
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(errors="backslashreplace")
    cli = _parser()
    args = cli.parse_args(argv)
    if args.command == "regions":
        data = regions.catalog()
        _print(data if args.json else "\n".join(
            f"{r['country']}  {r['city']}  {r['zone']}  {'、'.join(r['languages'])}" for r in data), args.json)
        return 0
    if args.command == "region":
        try:
            result = regions.review(args.country, args.city)
        except ValueError:
            _print({"error": "invalid_region"} if args.json else
                   "请选择清单里的地区。美国需指定城市，国家与城市要一致。", args.json)
            return 2
        _print(result if args.json else regions.format_report(result), args.json)
        return 0 if result["zone_status"] == "match" else 1

    paths = args.paths
    if args.stdin:
        if paths:
            cli.error("exclusive")
        paths = [Path(line.rstrip("\r\n")) for line in sys.stdin if line.strip()]
    if not paths:
        cli.error("no files")
    root = Path(__file__).resolve().parents[1]
    try:
        if not all((root / name).is_file() for name in ("risk_model.py", "audit_account_export.py")):
            raise ImportError
        from . import accounts
    except ImportError:
        _print({"error": "missing_host"} if args.json else
               "未找到主项目的审计组件。请把 haven_offline 整个目录放到 Claude Haven 源码根目录后再试。", args.json)
        return 2
    result = accounts.review(paths)
    _print(result if args.json else accounts.format_report(result), args.json)
    return 0 if all(item["status"] == "ok" for item in result["items"]) else 1


if __name__ == "__main__":
    raise SystemExit(main())
