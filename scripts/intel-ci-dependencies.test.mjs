import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { chmod, lstat, mkdir, mkdtemp, readdir, readFile, readlink, realpath, rm, writeFile } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

// Homebrew no longer publishes Intel bottles, so whatever the Intel job asks
// Homebrew to install or upgrade is compiled on the runner. These tests run
// the workflow's own dependency step with stand-ins for brew and python3 and
// record what it asks for.

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const workflowPath = process.env.CAGE_INTEL_WORKFLOW || path.join(repoRoot, ".github", "workflows", "macos-intel-build.yml");
const runtimeScript = path.join(repoRoot, "scripts", "build-intel-macos-runtime.sh");
const bashPath = process.platform === "darwin" ? "/bin/bash" : "bash";
const stepName = "Install Intel runtime build dependencies";

function workflowSteps(name) {
  const lines = readFileSync(workflowPath, "utf8").split("\n");
  const indentOf = (line) => line.search(/\S/);
  const steps = [];
  for (let i = 0; i < lines.length; i++) {
    const start = /^(\s*)- name: (.*)$/.exec(lines[i]);
    if (!start || start[2] !== name) continue;
    const indent = start[1].length + 2;
    const step = { env: {}, run: "" };
    let j = i + 1;
    while (j < lines.length && (lines[j].trim() === "" || indentOf(lines[j]) >= indent)) {
      const key = /^\s*(\w+):\s*(.*)$/.exec(lines[j]);
      if (key && indentOf(lines[j]) === indent && key[1] === "env") {
        for (j++; j < lines.length && indentOf(lines[j]) > indent; j++) {
          const pair = /^\s*([A-Z0-9_]+):\s*'?([^']*)'?\s*$/.exec(lines[j]);
          if (pair) step.env[pair[1]] = pair[2];
        }
        continue;
      }
      if (key && indentOf(lines[j]) === indent && key[1] === "run" && key[2] === "|") {
        const body = [];
        for (j++; j < lines.length && (lines[j].trim() === "" || indentOf(lines[j]) > indent); j++) {
          body.push(lines[j].slice(indent + 2));
        }
        step.run = `${body.join("\n").trimEnd()}\n`;
        continue;
      }
      j++;
    }
    steps.push(step);
  }
  return steps;
}

const brewStandIn = `#!/bin/sh
printf 'brew\\t%s\\t%s\\n' "\${HOMEBREW_NO_INSTALL_UPGRADE:-}" "$*" >> "$CALLS"
`;

// python3 -m venv DIR makes DIR/bin/python; its "pip install -r FILE" records
// the arguments and the requirements, then provides DIR/bin/meson.
const venvPythonStandIn = `#!/bin/sh
printf 'venv-python\\t%s\\n' "$*" >> "$CALLS"
[ "$1 $2 $3" = "-m pip install" ] || exit 1
req=
prev=
for arg in "$@"; do
  [ "$prev" = -r ] && req=$arg
  prev=$arg
done
while IFS= read -r line; do printf 'requirement\\t%s\\n' "$line" >> "$CALLS"; done < "$req"
dir=$(dirname "$0")
printf '#!/bin/sh\\necho 1.12.1\\n' > "$dir/meson"
chmod +x "$dir/meson"
`;

const pythonStandIn = `#!/bin/sh
printf 'python3\\t%s\\n' "$*" >> "$CALLS"
[ "$1 $2" = "-m venv" ] || exit 1
mkdir -p "$3/bin"
cp "$VENV_PYTHON" "$3/bin/python"
chmod +x "$3/bin/python"
ln -s python "$3/bin/python3"
`;

async function runDependencyStep(t, step) {
  const root = await mkdtemp(path.join(await realpath(os.tmpdir()), "cage-intel-deps-"));
  t.after(() => rm(root, { recursive: true, force: true }));
  const bin = path.join(root, "bin");
  const runnerTemp = path.join(root, "runner-temp");
  const githubPath = path.join(root, "github-path");
  const calls = path.join(root, "calls");
  const venvPython = path.join(root, "venv-python");
  await mkdir(bin);
  await mkdir(runnerTemp);
  await writeFile(githubPath, "");
  await writeFile(calls, "");
  await writeFile(path.join(bin, "brew"), brewStandIn);
  await writeFile(path.join(bin, "python3"), pythonStandIn);
  await writeFile(venvPython, venvPythonStandIn);
  await chmod(path.join(bin, "brew"), 0o755);
  await chmod(path.join(bin, "python3"), 0o755);
  const res = spawnSync(bashPath, ["--noprofile", "--norc", "-eo", "pipefail", "-c", step.run], {
    encoding: "utf8",
    env: {
      ...process.env,
      ...step.env,
      PATH: `${bin}:${process.env.PATH}`,
      RUNNER_TEMP: runnerTemp,
      GITHUB_PATH: githubPath,
      CALLS: calls,
      VENV_PYTHON: venvPython,
    },
  });
  assert.equal(res.status, 0, `${res.stdout}\n${res.stderr}`);
  const recorded = (await readFile(calls, "utf8")).split("\n").filter(Boolean).map((line) => line.split("\t"));
  const pathEntries = (await readFile(githubPath, "utf8")).split("\n").filter(Boolean);
  return { recorded, pathEntries, stdout: res.stdout };
}

function runtimeBrewLookups() {
  const script = readFileSync(runtimeScript, "utf8");
  const loop = /for formula in ([a-z0-9@ ]+); do\n\s*if prefix=\$\(brew --prefix/.exec(script);
  assert.ok(loop, "the runtime script's Homebrew pkg-config lookup was not found");
  return loop[1].trim().split(/\s+/);
}

test("both Intel jobs install their build dependencies with the same step", () => {
  const steps = workflowSteps(stepName);
  assert.equal(steps.length, 2, "expected the checks and release jobs");
  assert.deepEqual(steps[1], steps[0]);
});

test("Homebrew is asked only to install missing formulae, never to upgrade or to build Python", async (t) => {
  const { recorded } = await runDependencyStep(t, workflowSteps(stepName)[0]);
  const brew = recorded.filter(([tool]) => tool === "brew");
  assert.ok(brew.length > 0, "the step installs nothing from Homebrew");
  const installed = new Set();
  for (const [, noUpgrade, args] of brew) {
    const [command, ...formulae] = args.split(" ");
    assert.equal(command, "install", `brew ${args}`);
    assert.equal(noUpgrade, "1", `brew ${args} may upgrade installed formulae`);
    for (const formula of formulae) installed.add(formula);
  }
  for (const compiledHere of ["glib", "pcre2", "meson"]) {
    assert.ok(!installed.has(compiledHere), `Homebrew installs ${compiledHere}`);
  }
  assert.deepEqual([...installed].filter((formula) => /^python(@|$)/.test(formula)), []);
  for (const formula of ["gettext", "libffi", "pixman", "pkgconf", "ninja", ...runtimeBrewLookups()]) {
    assert.ok(installed.has(formula), `${formula} is not installed`);
  }
});

test("meson comes from a hash-pinned wheel and only its command joins PATH", async (t) => {
  const { recorded, pathEntries } = await runDependencyStep(t, workflowSteps(stepName)[0]);
  const pip = recorded.filter(([tool]) => tool === "venv-python").map(([, args]) => args);
  assert.equal(pip.length, 1, "expected one pip install");
  for (const flag of ["--require-hashes", "--no-deps", "--only-binary :all:"]) {
    assert.ok(pip[0].includes(flag), `pip install lacks ${flag}`);
  }
  const requirements = recorded.filter(([tool]) => tool === "requirement").map(([, line]) => line);
  assert.equal(requirements.length, 1);
  assert.match(requirements[0], /^meson==\d+\.\d+\.\d+ --hash=sha256:[0-9a-f]{64}$/);
  assert.equal(pathEntries.length, 1, "expected one PATH entry");
  assert.deepEqual(await readdir(pathEntries[0]), ["meson"]);
  const link = path.join(pathEntries[0], "meson");
  assert.ok((await lstat(link)).isSymbolicLink());
  assert.match(await readlink(link), /\/meson-venv\/bin\/meson$/);
  const version = spawnSync(link, ["--version"], { encoding: "utf8" });
  assert.equal(version.stdout.trim(), "1.12.1");
});

test("the runtime cache key lists only formulae the step installs, and meson's version", async (t) => {
  const { recorded } = await runDependencyStep(t, workflowSteps(stepName)[0]);
  const installed = new Set(
    recorded.filter(([tool]) => tool === "brew").flatMap(([, , args]) => args.split(" ").slice(1)),
  );
  const [describe] = workflowSteps("Describe the Intel runtime build inputs");
  const listed = /brew list --versions ([a-z0-9@ ]+)\n/.exec(describe.run);
  assert.ok(listed, "the cache key no longer lists Homebrew versions");
  for (const formula of listed[1].trim().split(/\s+/)) {
    assert.ok(installed.has(formula), `brew list --versions ${formula} fails when the step did not install it`);
  }
  assert.match(describe.run, /meson --version/);
});

function jobTimeout(job) {
  const lines = readFileSync(workflowPath, "utf8").split("\n");
  const start = lines.indexOf(`  ${job}:`);
  assert.notEqual(start, -1, `the workflow has no ${job} job`);
  for (const line of lines.slice(start + 1)) {
    if (/^  \S/.test(line)) break;
    const minutes = /^    timeout-minutes: (\d+)\s*$/.exec(line);
    if (minutes) return Number(minutes[1]);
  }
  return undefined;
}

test("the checks job leaves room for a slow runner that restores no cache", () => {
  // Run 49786621038: a runner about half as fast as all4's, with neither the
  // runtime nor the Go cache restored, needed 69 of 75 minutes.
  const minutes = jobTimeout("checks");
  assert.ok(minutes >= 90, `the checks job stops after ${minutes} minutes; a slow runner without caches needed 69`);
});
