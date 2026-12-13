// Check Git's file modes even on a Windows checkout using materialized links.
import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { posix as path } from "node:path";
import { fileURLToPath } from "node:url";

test("the 26 bundled Lima aliases are links to tracked files inside Lima", () => {
  const cwd = fileURLToPath(new URL("../third_party/lima/", import.meta.url));
  const git = (...args) => execFileSync("git", args, { cwd, encoding: "utf8" });
  const entries = git("ls-files", "--stage", "-z", ".").split("\0").filter(Boolean);
  const files = new Map(entries.map(entry => {
    const [meta, file] = entry.split("\t");
    const [mode, sha, stage] = meta.split(" ");
    assert.equal(stage, "0", file);
    return [file, mode === "120000" ? git("cat-file", "blob", sha) : null];
  }));
  let links = 0;
  for (const [start, value] of files) {
    if (value === null) continue;
    links++;
    const visited = new Set();
    let current = start;
    while (files.get(current) != null) {
      assert.ok(!visited.has(current), "link cycle at " + current);
      visited.add(current);
      const target = files.get(current);
      assert.ok(target && !path.isAbsolute(target), current);
      current = path.join(path.dirname(current), target);
      assert.ok(!current.startsWith("../") && files.has(current), start + " -> " + current);
    }
  }
  assert.equal(links, 26);
});
