import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import test from "node:test";
import { privateLines } from "./check-doc-privacy.mjs";

const file = "docs/review.md";
const sample = "synthetic-user";
const command = fileURLToPath(new URL("./check-doc-privacy.mjs", import.meta.url));
for (const [name, input] of [
  ["Windows", "D:\\Users\\00000\\workspace"],
  ["escaped backslashes", JSON.stringify("C:\\Users\\" + sample + "\\project")],
  ["mixed separators", "c:/users/合成 名称\\demo"],
  ["macOS", "本机路径/Users/" + sample + "/Documents"],
  ["Linux", "/home/" + sample + "/work"],
  ["file URL", "file:///Users/" + sample + "/project"],
  ["encoded path", "C%3A%5CUsers%5C" + sample + "%5Cproject"],
  ["Git Bash", "/d/Users/" + sample + "/src"],
]) {
  test("reports only the document and line for " + name, () => {
    assert.deepEqual(privateLines(file, "line one\r\n" + input + "\n"), [file + ":2"]);
  });
}
test("portable examples, relative paths and URLs are accepted", () => {
  for (const value of [".", "~/Workspace", "$HOME/docs", "%USERPROFILE%\\Desktop", "/Users/<name>/files", "https://example.org/users/info"]) {
    assert.deepEqual(privateLines(file, value), []);
  }
});
test("example exceptions match only their exact document and inline span", () => {
  const example = "\x60/home/alice/Projects/demo\x60";
  assert.deepEqual(privateLines("docs/linux.md", example), []);
  assert.deepEqual(privateLines(file, example), [file + ":1"]);
  assert.deepEqual(privateLines("docs/linux.md", example + " /home/" + sample), ["docs/linux.md:1"]);
  assert.deepEqual(privateLines("docs/linux.md", "\x60/home/alice/Projects/demo/private\x60"), ["docs/linux.md:1"]);
});
test("a container workdir does not hide another path", () => {
  const line = "--user cage --workdir /home/cage ";
  const name = "deploy/cloud/README.md";
  assert.deepEqual(privateLines(name, line), []);
  assert.deepEqual(privateLines(name, line + "/home/" + sample), [name + ":1"]);
});
test("the CLI keeps the original path out of diagnostics", () => {
  const result = spawnSync(process.execPath, [command, file], { input: "/Users/" + sample, encoding: "utf8" });
  assert.equal(result.status, 1);
  assert.equal(result.stdout, "");
  assert.equal(result.stderr.trim(), file + ":1");
});
