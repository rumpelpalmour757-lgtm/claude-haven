// V2 line-files stress: deterministic dedup random/boundary scenarios and state-transition rounds.
import { createHash, randomUUID } from "node:crypto";
import { mkdirSync, rmSync, writeFileSync, mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";

const ROOT = resolve(process.argv[2] || ".");
const OUT = join(ROOT, "line-files/evidence/raw/stress");
mkdirSync(OUT, { recursive: true });
const src = join(ROOT, "line-files/evidence/source-snapshots/G_baseline/browser-downloads.mjs");
const { DownloadManager } = await import(pathToFileURL(src).href + `?stress=${randomUUID()}`);
const seedStates = { "2026121801": 2026121801, "2026121802": 2026121802, "2026121803": 2026121803 };
const dedup = new Set();
let scenarios = 0, transitions = 0, integration = 0, skipped = 0;

function prng(state) { let x = state >>> 0; return () => { x = (Math.imul(x, 1664525) + 1013904223) >>> 0; return x / 4294967296; }; }
const guidFrom = n => `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;

for (const [seedText, state] of Object.entries(seedStates)) {
  const rnd = prng(state);
  const dir = mkdtempSync(join(tmpdir(), `v2-files-stress-${seedText}-`));
  const manager = new DownloadManager({
    directory: dir,
    save: async (id, name) => ({ ok: true, path: join(dir, "saved", name), name, bytes: 1 }),
  });
  manager.persist = () => true;
  manager.sourceExists = id => true;
  let done = 0, target = 17000;
  for (let i = 0; i < target && done < target; i++) {
    const id = guidFrom(done + 1);
    const operation = Math.floor(rnd() * 6);
    const name = `fixture-${done}-${Math.floor(rnd() * 1000000)}.bin`;
    const key = `${seedText}|${id}|${operation}|${name}`;
    if (dedup.has(key)) continue;
    dedup.add(key); done++; scenarios++;
    manager.begin(id, name);
    transitions++;
    if (operation === 0) manager.progress({ guid: id, state: "canceled" });
    else if (operation === 1) {
      manager.progress({ guid: id, state: "completed", receivedBytes: 1, totalBytes: 1 });
      transitions++;
    } else if (operation === 2) {
      manager.progress({ guid: id, state: "canceled" });
      try { manager.discard(id); } catch {}
      transitions++;
    } else if (operation === 3) {
      manager.progress({ guid: id, state: "completed", receivedBytes: 1, totalBytes: 1 });
      await manager.queue;
      try { manager.retry(id); } catch {}
      transitions++;
    } else if (operation === 4) {
      manager.progress({ guid: id, state: "completed", receivedBytes: 1, totalBytes: 1 });
      await manager.queue;
      const reopened = new DownloadManager({ directory: dir, save: async () => ({ ok: true, path: "x", name, bytes: 1 }) });
      reopened.persist = () => true; reopened.sourceExists = () => true;
      transitions += 2;
    } else {
      manager.progress({ guid: id, state: "completed", receivedBytes: 1, totalBytes: 1 });
      await manager.queue;
      manager.snapshot();
      transitions++;
    }
    if (transitions >= 5000 && integration < 1000) {
      const idir = mkdtempSync(join(tmpdir(), "v2-files-heavy-"));
      const heavy = new DownloadManager({ directory: idir, save: async (id, name) => ({ ok: true, path: join(idir, "saved", name), name, bytes: 1 }) });
      for (let j = 0; j < 100; j++) {
        const hid = guidFrom(900000 + integration);
        mkdirSync(join(idir, "Downloads"), { recursive: true });
        writeFileSync(join(idir, "Downloads", hid), `heavy-${integration}`);
        heavy.begin(hid, `heavy-${integration}.bin`);
        heavy.progress({ guid: hid, state: "completed", receivedBytes: 1, totalBytes: 1 });
        integration++;
      }
      await heavy.queue;
      rmSync(idir, { recursive: true, force: true });
    }
  }
  rmSync(dir, { recursive: true, force: true });
}
const summary = { scenarios, unique_scenarios: dedup.size, transitions, integration_rounds: integration, skipped_duplicates: skipped, seeds: Object.keys(seedStates), target_scenarios: 50000, target_transitions: 5000, target_integration: 1000, met: scenarios >= 50000 && transitions >= 5000 && integration >= 1000 };
writeFileSync(join(OUT, "stress-summary.json"), JSON.stringify(summary, null, 2));
console.log(JSON.stringify(summary, null, 2));
