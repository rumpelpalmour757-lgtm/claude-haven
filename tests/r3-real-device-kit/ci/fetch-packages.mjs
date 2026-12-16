#!/usr/bin/env node
// Test-only, for the kit's own cloud smoke (GitHub Actions). Never run on a
// personal computer: it uses the workflow's GITHUB_TOKEN through the gh CLI.
// Downloads one package artifact from a CI run of this repository, checks
// that the run was built from the expected full commit, and that the
// package matches the SHA256SUMS shipped in the same artifact.
//   node ci/fetch-packages.mjs --run <run id> --commit <40 hex> --artifact <name> --out <dir> [--json <file>]
// Prints and writes { run, commit, artifact, file, path, bytes, sha256, listed, sumsMatch }.
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { createReadStream } from 'node:fs';
import { mkdir, readFile, readdir, stat, writeFile } from 'node:fs/promises';
import { basename, dirname, join, resolve } from 'node:path';

const args = {};
for (let i = 2; i < process.argv.length; i++) { const a = process.argv[i]; if (a.startsWith('--')) args[a.slice(2)] = process.argv[i + 1]?.startsWith('--') || i + 1 >= process.argv.length ? true : process.argv[++i]; }
const repo = process.env.GITHUB_REPOSITORY;
const out = resolve(String(args.out ?? 'pkg'));
const patterns = [/^NativeCage-.*-windows-amd64-setup-unsigned\.exe$/, /^Cage-.*-macos-(arm64|amd64)-test\.tar\.gz$/, /^Cage-.*-linux-amd64\.deb$/];
const fail = (m) => { console.error('fetch-packages: ' + m); process.exit(1); };
if (!repo || !/^\d+$/.test(String(args.run)) || !/^[0-9a-f]{40}$/.test(String(args.commit)) || !args.artifact) fail('need GITHUB_REPOSITORY, --run, --commit (40 hex), --artifact');

function gh(argv) {
  const r = spawnSync('gh', argv, { encoding: 'utf8', maxBuffer: 64 << 20 });
  if (r.status !== 0) fail(`gh ${argv.slice(0, 3).join(' ')} failed: ${(r.stderr || '').slice(-500)}`);
  return r.stdout;
}
async function walk(dir) { const files = []; for (const e of await readdir(dir, { withFileTypes: true })) { const p = join(dir, e.name); if (e.isDirectory()) files.push(...await walk(p)); else files.push(p); } return files; }
async function sha256(path) { const h = createHash('sha256'); await new Promise((res, rej) => createReadStream(path).on('data', (d) => h.update(d)).on('end', res).on('error', rej)); return h.digest('hex'); }

const head = gh(['api', `repos/${repo}/actions/runs/${args.run}`, '--jq', '.head_sha']).trim();
if (head !== args.commit) fail(`run ${args.run} was built from ${head}, not ${args.commit}`);
await mkdir(out, { recursive: true });
gh(['run', 'download', String(args.run), '-R', repo, '-n', String(args.artifact), '-D', out]);
const files = await walk(out);
const pkg = files.find((f) => patterns.some((p) => p.test(basename(f))));
if (!pkg) fail(`no package in artifact ${args.artifact}`);
const sumsFile = files.find((f) => basename(f) === 'SHA256SUMS' && dirname(f) === dirname(pkg));
const listed = sumsFile ? (await readFile(sumsFile, 'utf8')).split('\n').map((l) => l.trim().split(/\s+\*?/)).find((p) => p[1] === basename(pkg))?.[0] ?? null : null;
const result = { run: Number(args.run), commit: head, artifact: String(args.artifact), file: basename(pkg), path: pkg, bytes: (await stat(pkg)).size, sha256: await sha256(pkg), listed };
result.sumsMatch = listed === result.sha256;
console.log(JSON.stringify(result));
if (args.json) await writeFile(resolve(String(args.json)), JSON.stringify(result, null, 2) + '\n');
if (!result.sumsMatch) fail(`${result.file} sha256 ${result.sha256} does not match the artifact's SHA256SUMS (${listed})`);
