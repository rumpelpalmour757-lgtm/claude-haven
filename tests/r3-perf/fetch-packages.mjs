#!/usr/bin/env node
// Download one platform's package for every version in plan.json from the CI
// run that built it, after checking the run's full commit. Then check the
// package against that build's SHA256SUMS (and an expected SHA-256 if the
// plan gives one). Writes <out>/packages.json; exits non-zero on a mismatch.
//   node fetch-packages.mjs --platform linux|windows-2025|windows-2022|macos-arm64|macos-amd64 --out <dir>
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdir, readFile, readdir, writeFile, stat } from 'node:fs/promises';
import { join, resolve, dirname, basename } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from './lib/util.mjs';

const args = parseArgs(process.argv.slice(2));
const here = dirname(fileURLToPath(import.meta.url));
const plan = JSON.parse(await readFile(join(here, 'plan.json'), 'utf8'));
const platform = String(args.platform);
const out = resolve(String(args.out ?? 'packages'));
const repo = process.env.GITHUB_REPOSITORY;
const token = process.env.GH_TOKEN ?? process.env.GITHUB_TOKEN;
const artifactFor = { linux: 'cage-linux-amd64-test', 'windows-2025': 'cage-windows-amd64-test-windows-2025', 'windows-2022': 'cage-windows-amd64-test-windows-2022', 'macos-arm64': 'cage-macos-arm64-test', 'macos-amd64': 'cage-macos-amd64-test' };
const packagePattern = { linux: /^Cage-.*-linux-amd64\.deb$/, windows: /^NativeCage-.*-windows-amd64-setup-unsigned\.exe$/, macos: /^Cage-.*-macos-(arm64|amd64)-test\.tar\.gz$/ };
const family = platform.startsWith('windows') ? 'windows' : platform.startsWith('macos') ? 'macos' : 'linux';
if (!artifactFor[platform]) { console.error('unknown platform ' + platform); process.exit(2); }

async function api(path) {
  const r = await fetch(`https://api.github.com/repos/${repo}/${path}`, { headers: { authorization: `Bearer ${token}`, accept: 'application/vnd.github+json' } });
  if (!r.ok) throw new Error(`${path}: ${r.status}`);
  return r.json();
}
async function walk(dir) { const files = []; for (const e of await readdir(dir, { withFileTypes: true })) { const p = join(dir, e.name); if (e.isDirectory()) files.push(...await walk(p)); else files.push(p); } return files; }
async function sha256(path) { const h = createHash('sha256'); h.update(await readFile(path)); return h.digest('hex'); }

const results = []; let bad = false;
for (const v of plan.versions) {
  const run = await api(`actions/runs/${v.run}`);
  const entry = { label: v.label, commit: v.commit, run: v.run, runCommit: run.head_sha, runConclusion: run.conclusion, runBranch: run.head_branch };
  if (run.head_sha !== v.commit) { entry.error = 'the CI run was built from another commit'; bad = true; results.push(entry); continue; }
  const list = await api(`actions/runs/${v.run}/artifacts?per_page=100`);
  const artifact = list.artifacts.find((a) => a.name === (v.artifacts?.[platform] ?? artifactFor[platform]));
  if (!artifact || artifact.expired) { entry.error = `artifact ${artifactFor[platform]} ${artifact ? 'expired' : 'missing'}`; bad = true; results.push(entry); continue; }
  entry.artifact = { name: artifact.name, id: artifact.id, created: artifact.created_at, expires: artifact.expires_at };
  const dir = join(out, v.label); await mkdir(dir, { recursive: true });
  const zip = join(out, `${v.label}.zip`);
  const r = await fetch(`https://api.github.com/repos/${repo}/actions/artifacts/${artifact.id}/zip`, { headers: { authorization: `Bearer ${token}` }, redirect: 'follow' });
  if (!r.ok) { entry.error = `download ${r.status}`; bad = true; results.push(entry); continue; }
  await writeFile(zip, Buffer.from(await r.arrayBuffer()));
  const unzip = process.platform === 'linux' ? spawnSync('unzip', ['-q', '-o', zip, '-d', dir], { stdio: 'inherit' }) : spawnSync('tar', ['-xf', zip, '-C', dir], { stdio: 'inherit' });
  if (unzip.status !== 0) { entry.error = 'unzip failed'; bad = true; results.push(entry); continue; }
  const files = await walk(dir);
  const pkg = files.find((f) => packagePattern[family].test(basename(f)));
  const sums = files.find((f) => basename(f) === 'SHA256SUMS' && dirname(f) === dirname(pkg ?? ''));
  if (!pkg || !sums) { entry.error = 'package or SHA256SUMS missing from the artifact'; bad = true; results.push(entry); continue; }
  const listed = (await readFile(sums, 'utf8')).split('\n').map((l) => l.trim().split(/\s+\*?/)).find((p) => p[1] === basename(pkg))?.[0];
  entry.package = { file: basename(pkg), path: pkg, bytes: (await stat(pkg)).size, sha256: await sha256(pkg), listed: listed ?? null };
  entry.sumsMatch = listed === entry.package.sha256;
  if (v.sha256?.[platform]) { entry.expectedSha256 = v.sha256[platform]; entry.expectedMatch = v.sha256[platform] === entry.package.sha256; }
  if (!entry.sumsMatch || entry.expectedMatch === false) bad = true;
  results.push(entry);
  console.log(`${v.label}: ${entry.package.file} sha256=${entry.package.sha256} sums=${entry.sumsMatch} run=${v.run} commit=${run.head_sha}`);
}
await writeFile(join(out, 'packages.json'), JSON.stringify({ platform, scale: plan.scale, versions: results }, null, 2));
if (bad) { console.error(JSON.stringify(results.filter((x) => x.error || x.sumsMatch === false || x.expectedMatch === false), null, 1)); process.exit(1); }
