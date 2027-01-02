"""检查全过的修改自动合进 main。由 .github/workflows/auto-merge.yml 在 main 上运行，不检出也不执行 PR 里的代码。

每次运行把开着的 PR 逐个核对，最多合一个。少一条就不合，原因写进运行摘要：
  - 来自本仓库的 claude/ 或 duet/ 分支，目标是 main，不是草稿，没有 no-automerge 标签，没人要求修改；
  - 没碰 HOLD 里的文件（改名前后的路径都算），也没带进 codex/ 分支的提交；
  - 已经包含 main 的最新提交，这样合进去的内容就是检查跑过的内容；
  - 按 main 上各工作流的触发条件，该跑的 pull_request 检查都跑过，提交上的检查全部是 success。
    排队、跳过、取消、没启动都不算通过。
读不懂工作流的触发条件，或任何一次 API 调用失败，整次运行报错退出，不合并。
合并不会启动发布：release.yml 只能手动运行，这里也没有启动工作流的权限。
"""

import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time


OURS = ("claude/", "duet/")
LABEL = "no-automerge"
NOTIFY_FILE = ".github/workflows/auto-merge-notify.yml"
NOTIFY_JOB = "通知自动合并复查"
MAX_FILES = 300  # GitHub 的 paths 条件只看前 300 个文件，再多就判断不了哪些检查该跑。

# 碰到这些文件就留给用户决定。
HOLD = [(re.compile(pattern, re.IGNORECASE), reason) for pattern, reason in (
    (r"^\.github/", "改了 .github/ 下的文件"),
    (r"haven[_-]offline", "碰了 haven_offline"),
    # 生态分流：规则本体、直接拼规则的程序、手机配置，以及核对规则的检查（文件名都带 routing）。
    (r"routing|^mobile/|shadowrocket|v2rayng|qr\.(svg|png)$"
     r"|(^|/)(claude-doh-domains\.txt|machine_tunnel\.py|haven_guard\.py|refresh_allowlists\.py)$", "碰了生态分流"),
    # 公开网页，里面也展示分流规则。
    (r"^docs/[^/]+\.(html|css|js)$", "改了公开网页"),
)]


class Refused(Exception):
    """这个 PR 这次不合。"""


class ApiError(Exception):
    pass


class GitHub:
    def __init__(self, repo):
        self.repo = repo

    def call(self, method, path, body=None):
        command = ["gh", "api", "-X", method, f"repos/{self.repo}/{path}"]
        if body is not None:
            command += ["--input", "-"]
        done = subprocess.run(command, input=None if body is None else json.dumps(body),
                              capture_output=True, text=True, encoding="utf-8", timeout=60)
        if done.returncode:
            raise ApiError(f"{method} {path}: {done.stderr.strip()}")
        return json.loads(done.stdout)

    def get(self, path):
        return self.call("GET", path)

    def every(self, path, key=None):
        items, page = [], 1
        while True:
            data = self.get(f"{path}{'&' if '?' in path else '?'}per_page=100&page={page}")
            batch = data[key] if key else data
            items += batch
            if len(batch) < 100:
                return items
            page += 1


def pull_request_trigger(text, name):
    """工作流的 pull_request 条件；没有就返回 None。只认本仓库用的写法，别的写法报错，不猜。"""
    block = re.search(r"^on:(.*)\n((?:(?:[ #].*)?\n)*)", text, re.MULTILINE)
    if not block or block[1].strip():
        raise ValueError(f"{name}: 读不懂 on:")
    found, key = None, None
    for line in block[2].splitlines():
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        if not line.startswith("   "):
            if not re.fullmatch(r"  [a-z_]+:", line):
                raise ValueError(f"{name}: 读不懂 {line.strip()}")
            if line == "  pull_request:":
                found = {}
                key = ""
            else:
                key = None
        elif key is None:
            continue  # 别的触发方式
        elif inline := re.fullmatch(r"    (branches|types): \[([\w, /.-]+)\]", line):
            found[inline[1]] = re.split(r",\s*", inline[2])
            key = ""
        elif line == "    paths:":
            key = "paths"
            found[key] = []
        elif key == "paths" and (item := re.fullmatch(r"      - '([\w./*-]+)'", line)):
            found[key].append(item[1])
        else:
            raise ValueError(f"{name}: 读不懂 {line.strip()}")
    return found


def path_matches(pattern, path):
    regex = re.escape(pattern).replace(r"\*\*", ".*").replace(r"\*", "[^/]*")
    return re.fullmatch(regex, path, re.DOTALL) is not None


def expected_checks(triggers, files):
    """这些文件改动之后，哪些工作流一定要有 pull_request 运行。"""
    return {
        name for name, trigger in triggers.items()
        if trigger is not None
        and "synchronize" in trigger.get("types", ["synchronize"])
        and "main" in trigger.get("branches", ["main"])
        and ("paths" not in trigger or any(path_matches(p, f) for p in trigger["paths"] for f in files))
    }


def require(condition, reason):
    if not condition:
        raise Refused(reason)


def check_basics(pr, repo):
    require(pr["state"] == "open", "不是开着的")
    require(pr["draft"] is False, "还是草稿")
    require(pr["base"]["ref"] == "main", "目标不是 main")
    require((pr["head"]["repo"] or {}).get("full_name") == repo, "来自别的仓库")
    require(pr["head"]["ref"].startswith(OURS), "不是 claude/ 或 duet/ 分支")
    require(all(label["name"] != LABEL for label in pr["labels"]), f"有 {LABEL} 标签")


def check_files(api, pr):
    require(pr["changed_files"] <= MAX_FILES, f"改动超过 {MAX_FILES} 个文件")
    listed = api.every(f"pulls/{pr['number']}/files")
    require(len(listed) == pr["changed_files"], "改动文件列表不完整")
    files = {name for item in listed for name in (item["filename"], item.get("previous_filename")) if name}
    for pattern, reason in HOLD:
        hits = sorted(name for name in files if pattern.search(name))
        require(not hits, f"{reason}（{'、'.join(hits[:3])}）")
    return files


def check_reviews(api, number):
    last = {}
    for review in api.every(f"pulls/{number}/reviews"):
        if review["state"] not in ("COMMENTED", "PENDING"):
            last[(review["user"] or {}).get("login")] = review["state"]
    require("CHANGES_REQUESTED" not in last.values(), "有人要求修改")


def check_history(api, head, main):
    behind = api.get(f"compare/{main}...{head}")["behind_by"]
    require(behind == 0, f"落后 main {behind} 个提交")

    def beyond_main(sha):
        return {commit["sha"] for commit in api.every(f"compare/{main}...{sha}", "commits")}

    ours = beyond_main(head)
    for branch in api.every("branches"):
        if branch["name"].startswith("codex/"):
            require(not ours & beyond_main(branch["commit"]["sha"]), f"和 {branch['name']} 有共同的提交")


def check_ci(api, head, expected):
    runs = [run for run in api.every(f"actions/runs?head_sha={head}", "workflow_runs")
            if run["path"].split("@")[0] != NOTIFY_FILE]
    started = {run["path"].split("@")[0] for run in runs if run["event"] == "pull_request"}
    require(expected, "没有该跑的检查")
    require(expected <= started, f"检查没启动：{'、'.join(sorted(Path(p).name for p in expected - started))}")
    # 整次运行和里面每个任务都要是 success。任务被跳过时，整次运行仍可能显示 success。
    jobs = [job for job in api.every(f"commits/{head}/check-runs", "check_runs") if job["name"] != NOTIFY_JOB]
    bad = sorted({item["name"] for item in runs + jobs
                  if item["status"] != "completed" or item["conclusion"] != "success"})
    require(jobs and not bad, f"检查没有全部通过：{'、'.join(bad) or '没有结果'}")
    status = api.get(f"commits/{head}/status")
    require(status["total_count"] == 0 or status["state"] == "success", "提交状态没有全部通过")


def check_unchanged(api, number, repo, head, main, sleep):
    """合并前最后再读一遍。GitHub 可能还在算有没有冲突，稍等两次。"""
    for delay in (0, 3, 6):
        sleep(delay)
        pr = api.get(f"pulls/{number}")
        if pr["mergeable"] is not None and pr["mergeable_state"] != "unknown":
            break
    check_basics(pr, repo)
    require(pr["head"]["sha"] == head, "核对期间 PR 有新提交")
    require(pr["mergeable"] is True and pr["mergeable_state"] == "clean", "有冲突或合并受限")
    require(api.get("git/ref/heads/main")["object"]["sha"] == main, "核对期间 main 变了")


def run(api, repo, main, triggers, say, sleep=time.sleep):
    """核对所有开着的 PR，合并第一个合格的。合一个以后别的都落后了，不用再看。"""
    for number in sorted(pr["number"] for pr in api.every("pulls?state=open&base=main")):
        try:
            pr = api.get(f"pulls/{number}")
            head = pr["head"]["sha"]
            check_basics(pr, repo)
            files = check_files(api, pr)
            check_reviews(api, number)
            check_history(api, head, main)
            check_ci(api, head, expected_checks(triggers, files))
            check_unchanged(api, number, repo, head, main, sleep)
        except Refused as reason:
            say(f"#{number} 不合：{reason}")
            continue
        try:
            # 带上 sha：这一刻又有新提交的话，GitHub 会拒绝。
            merged = api.call("PUT", f"pulls/{number}/merge", {"merge_method": "merge", "sha": head})
        except ApiError:
            if api.get(f"pulls/{number}")["merged"]:
                say(f"#{number} 刚被别人合并")
                return
            raise
        say(f"已合并 #{number}（{head}），合并提交 {merged['sha']}")
        parents = [parent["sha"] for parent in api.get(f"git/commits/{merged['sha']}")["parents"]]
        if parents != [main, head]:
            raise RuntimeError(f"#{number} 合并的同时 main 进了别的提交，合在一起的内容没测过，请在 main 上跑一次“测试”")
        return


def main():
    root = Path(__file__).resolve().parent.parent
    sha = subprocess.run(["git", "rev-parse", "HEAD"], cwd=root, check=True,
                         capture_output=True, text=True).stdout.strip()
    triggers = {f".github/workflows/{path.name}": pull_request_trigger(path.read_text(encoding="utf-8"), path.name)
                for path in sorted((root / ".github" / "workflows").glob("*.y*ml"))}

    def say(text):
        print(text, flush=True)
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as summary:
            summary.write(f"- {text}\n")

    repo = os.environ["GITHUB_REPOSITORY"]
    run(GitHub(repo), repo, sha, triggers, say)


if __name__ == "__main__":
    sys.exit(main())
