"""自动合并该拦的都拦：用假的 GitHub 接口，每种不该合的情况各一项。"""

import copy
import importlib.util
from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parent
SCRIPT = ROOT / ".github" / "auto_merge.py"
WORKFLOWS = ROOT / ".github" / "workflows"
REPO = "owner/kit"
MAIN, HEAD, CODEX = "a" * 40, "b" * 40, "c" * 40


def load():
    spec = importlib.util.spec_from_file_location("auto_merge", SCRIPT)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def finished(name, conclusion="success", status="completed", **more):
    return {"name": name, "status": status, "conclusion": conclusion, **more}


def workflow_run(file, event="pull_request", **more):
    return finished(file, path=f".github/workflows/{file}", event=event, **more)


@unittest.skipUnless(SCRIPT.is_file(), "Release archives exclude .github")
class AutoMergeTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.am = load()
        cls.triggers = {
            f".github/workflows/{path.name}": cls.am.pull_request_trigger(path.read_text(encoding="utf-8"), path.name)
            for path in WORKFLOWS.glob("*.yml")
        }

    def setUp(self):
        self.pr = {
            "number": 7, "state": "open", "draft": False, "merged": False, "labels": [], "changed_files": 1,
            "base": {"ref": "main"}, "mergeable": True, "mergeable_state": "clean",
            "head": {"sha": HEAD, "ref": "claude/fix", "repo": {"full_name": REPO}},
        }
        self.reread = {}  # 合并前最后一次读到的不同之处
        self.files = [{"filename": "network_monitor.py"}]
        self.reviews = []
        self.behind = 0
        self.commits = {HEAD: [HEAD], CODEX: [CODEX]}
        self.runs = [workflow_run(name) for name in ("tests.yml", "routing-live.yml", "desktop-app.yml")]
        self.jobs = [finished("ubuntu-latest")]
        self.status = {"total_count": 0, "state": "pending"}
        self.main_now = MAIN
        self.parents = [MAIN, HEAD]
        self.merge_error = False
        self.calls, self.said = [], []

    # 假接口：和 auto_merge.GitHub 一样的三个方法
    def every(self, path, key=None):
        path = path.split("?")[0]
        if path.startswith("compare/"):
            return [{"sha": sha} for sha in self.commits[path.split("...")[1]]]
        return {
            "pulls": [{"number": 7}], "pulls/7/files": self.files, "pulls/7/reviews": self.reviews,
            "branches": [{"name": "claude/fix", "commit": {"sha": HEAD}}, {"name": "codex/x", "commit": {"sha": CODEX}}],
            "actions/runs": self.runs, f"commits/{HEAD}/check-runs": self.jobs,
        }[path]

    def get(self, path):
        if path == "pulls/7":
            self.calls.append("read")
            pr = copy.deepcopy(self.pr)
            return pr if self.calls.count("read") == 1 else {**pr, **self.reread}
        return {
            f"compare/{MAIN}...{HEAD}": {"behind_by": self.behind}, f"commits/{HEAD}/status": self.status,
            "git/ref/heads/main": {"object": {"sha": self.main_now}},
            "git/commits/merge": {"parents": [{"sha": sha} for sha in self.parents]},
        }[path]

    def call(self, method, path, body=None):
        self.calls.append((method, path, body))
        if self.merge_error:
            raise self.am.ApiError("405")
        return {"merged": True, "sha": "merge"}

    def go(self):
        self.am.run(self, REPO, MAIN, self.triggers, self.said.append, sleep=lambda seconds: None)
        return [call for call in self.calls if call != "read"]

    def refused(self, reason):
        self.assertEqual(self.go(), [])
        self.assertEqual(len(self.said), 1)
        self.assertIn(reason, self.said[0])

    def test_merges_exactly_the_checked_commit(self):
        for branch in ("claude/fix", "duet/fix"):
            with self.subTest(branch=branch):
                self.setUp()
                self.pr["head"]["ref"] = branch
                self.assertEqual(self.go(), [("PUT", "pulls/7/merge", {"merge_method": "merge", "sha": HEAD})])

    def test_draft(self):
        self.pr["draft"] = True
        self.refused("还是草稿")

    def test_label(self):
        self.pr["labels"] = [{"name": "no-automerge"}]
        self.refused("no-automerge")

    def test_other_branches_forks_and_targets(self):
        for change, reason in (
            (lambda pr: pr["head"].update(ref="codex/claude-profile-review"), "不是 claude/ 或 duet/ 分支"),
            (lambda pr: pr["head"].update(ref="release/x"), "不是 claude/ 或 duet/ 分支"),
            (lambda pr: pr["head"].update(repo={"full_name": "stranger/kit"}), "来自别的仓库"),
            (lambda pr: pr["head"].update(repo=None), "来自别的仓库"),
            (lambda pr: pr["base"].update(ref="claude/other"), "目标不是 main"),
        ):
            with self.subTest(reason=reason):
                self.setUp()
                change(self.pr)
                self.refused(reason)

    def test_codex_commits_inside_our_branch(self):
        self.commits[HEAD].append(CODEX)
        self.refused("和 codex/x 有共同的提交")

    def test_held_files_including_renames(self):
        for name, reason in (
            (".github/workflows/tests.yml", ".github/"), (".github/auto_merge.py", ".github/"),
            ("haven_offline/regions.py", "haven_offline"),
            ("routing-claude-ecosystem.json", "生态分流"), ("src/routing-template.json", "生态分流"),
            ("build_routing.py", "生态分流"), ("claude-doh-domains.txt", "生态分流"),
            ("machine_tunnel.py", "生态分流"), ("haven_guard.py", "生态分流"), ("refresh_allowlists.py", "生态分流"),
            ("mobile/shadowrocket-local-proxy.conf", "生态分流"), ("ui/iphone-qr.svg", "生态分流"),
            ("test_invariants_routing.py", "生态分流"), ("docs/app.js", "公开网页"),
        ):
            for item in ({"filename": name}, {"filename": "moved.py", "previous_filename": name}):
                with self.subTest(item=item):
                    self.setUp()
                    self.files = [item]
                    self.refused(reason)

    def test_incomplete_or_huge_file_list(self):
        self.pr["changed_files"] = 2
        self.refused("文件列表不完整")
        self.setUp()
        self.pr["changed_files"] = 301
        self.refused("超过 300 个文件")

    def test_changes_requested(self):
        self.reviews = [{"state": state, "user": {"login": "a"}} for state in ("APPROVED", "CHANGES_REQUESTED", "COMMENTED")]
        self.refused("要求修改")

    def test_behind_main(self):
        self.behind = 2
        self.refused("落后 main 2 个提交")

    def test_unfinished_or_failed_checks(self):
        for status, conclusion in (("completed", "failure"), ("completed", "cancelled"), ("completed", "skipped"),
                                   ("completed", "neutral"), ("queued", None), ("in_progress", None)):
            for target in ("runs", "jobs"):
                with self.subTest(target=target, status=status, conclusion=conclusion):
                    self.setUp()
                    getattr(self, target)[0].update(status=status, conclusion=conclusion)
                    self.refused("检查没有全部通过")

    def test_check_that_never_started(self):
        del self.runs[2]
        self.refused("检查没启动：desktop-app.yml")

    def test_push_run_does_not_replace_the_pull_request_run(self):
        self.runs[0]["event"] = "push"
        self.refused("检查没启动：tests.yml")

    def test_checks_follow_the_changed_files(self):
        everywhere = {"tests.yml", "routing-live.yml", "desktop-app.yml"}
        for name, extra in (
            ("README.md", set()), ("exit_check.py", {"exit-check-live.yml"}),
            ("leak-check.html", {"leak-check-live.yml"}), ("Test-ProxyState.ps1", {"windows-live.yml"}),
            ("tools/ci/windows-live.ps1", {"windows-live.yml"}),
            ("macos_haven.py", {"haven-isolation.yml"}), ("tools/haven.py", set()),
            ("machine_network.py", {"workbench.yml"}),
        ):
            with self.subTest(name=name):
                expected = self.am.expected_checks(self.triggers, {name})
                self.assertEqual({Path(path).name for path in expected}, everywhere | extra)

    def test_failing_commit_status(self):
        self.status = {"total_count": 1, "state": "pending"}
        self.refused("提交状态")

    def test_changes_during_the_check(self):
        for reread, reason in (
            ({"draft": True}, "还是草稿"), ({"labels": [{"name": "no-automerge"}]}, "no-automerge"),
            ({"head": {"sha": CODEX, "ref": "claude/fix", "repo": {"full_name": REPO}}}, "新提交"),
            ({"mergeable": False, "mergeable_state": "dirty"}, "有冲突"),
            ({"mergeable": None, "mergeable_state": "unknown"}, "有冲突或合并受限"),
        ):
            with self.subTest(reread=reread):
                self.setUp()
                self.reread = reread
                self.refused(reason)
        self.setUp()
        self.main_now = CODEX
        self.refused("main 变了")

    def test_someone_else_merged_it_first(self):
        self.merge_error = True
        self.reread = {"merged": True}
        # 合并前的最后一次读取仍是开着的，所以这里只看合并失败之后的处理。
        self.go()
        self.assertIn("刚被别人合并", self.said[-1])
        self.setUp()
        self.merge_error = True
        with self.assertRaises(self.am.ApiError):
            self.go()

    def test_reports_when_main_moved_in_the_last_moment(self):
        self.parents = [CODEX, HEAD]
        with self.assertRaises(RuntimeError):
            self.go()

    def test_unknown_trigger_syntax_stops_everything(self):
        for text in ("on: [push, pull_request]\njobs:\n", "on:\n  pull_request:\n    paths-ignore:\n      - 'x'\njobs:\n",
                     "on:\n  pull_request:\n    paths:\n      - '!x'\njobs:\n", "on:\n  pull_request: {}\njobs:\n"):
            with self.subTest(text=text), self.assertRaises(ValueError):
                self.am.pull_request_trigger(text, "x.yml")

    def test_workflow_wiring(self):
        merge = (WORKFLOWS / "auto-merge.yml").read_text(encoding="utf-8")
        notify = (WORKFLOWS / "auto-merge-notify.yml").read_text(encoding="utf-8")
        # 关闭开关、只用 main 上的规则、没有启动工作流（发布）的权限
        self.assertIn("(vars.AUTO_MERGE == '' || vars.AUTO_MERGE == 'on') &&", merge)
        self.assertIn("ref: main", merge)
        self.assertIn("actions: read", merge)
        self.assertNotIn("pull_request_target", merge + notify)
        self.assertIn(f"name: {self.am.NOTIFY_JOB}\n", notify)
        names = re.search(r"^name: (.+)$", notify, re.MULTILINE)[1], "测试", "桌面应用构建与离线验收"
        for name in names:
            self.assertIn(f"      - {name}\n", merge)


if __name__ == "__main__":
    unittest.main()
