// V2 line-files B harness: real browser-downloads.mjs state machine with synthetic staged files.
import { createHash } from "node:crypto";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, join, resolve } from "node:path";
import { pathToFileURL } from "node:url";

const ROOT = resolve(process.argv[2] || ".");
const versions = process.argv.slice(3).length ? process.argv.slice(3) : ["G_baseline", "G", "W24", "W25", "W26", "W29", "W32", "main"];
const OUT = join(ROOT, "line-files/evidence/raw/B");
mkdirSync(OUT, { recursive: true });
const seeds = ["2026121801", "2026121802", "2026121803"];
const guid = n => `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
let all = [];

async function managerFor(version, dir, saveImpl) {
  const src = join(ROOT, "line-files/evidence/source-snapshots", version, "browser-downloads.mjs");
  const mod = await import(pathToFileURL(src).href + `?v=${createHash("sha256").update(version).digest("hex").slice(0,8)}`);
  return new mod.DownloadManager({ directory: dir, save: saveImpl });
}

async function scenario(version, kind, seed) {
  const dir = mkdtempSync(join(tmpdir(), `v2-files-b-${version}-`));
  const hash = {};
  try {
    const downloads = join(dir, "Downloads");
    mkdirSync(downloads, { recursive: true });
    const a = join(downloads, "profile-" + "a".repeat(24));
    const b = join(downloads, "profile-" + "b".repeat(24));
    mkdirSync(a); mkdirSync(b);
    const calls = [];
    const save = async (id, name) => {
      calls.push(["save", id, name]);
      try { return { ok: true, path: join(dir, "work", name), name, bytes: 1 }; }
      catch { return { ok: false, error: "fixture workspace unavailable" }; }
    };
    const m = await managerFor(version, dir, save);
    let ok = false, selection = "refused", discarded = false, detail = "";
    const g1 = guid(1), g2 = guid(2);
    if (kind === "same-name-distinct-content") {
      m.begin(g1, "report.txt"); m.begin(g2, "report.txt");
      writeFileSync(join(a, g1), "A-content"); writeFileSync(join(downloads, g2), "B-content");
      m.progress({ guid: g1, state: "completed", receivedBytes: 9, totalBytes: 9 });
      m.progress({ guid: g2, state: "completed", receivedBytes: 9, totalBytes: 9 });
      await m.queue;
      const r1 = new DownloadManagerWrap(m, g1).read();
      const r2 = new DownloadManagerWrap(m, g2).read();
      ok = r1 === "A-content" && r2 === "B-content";
      selection = `${r1}/${r2}`;
    } else if (["duplicate-in-profiles", "duplicate-in-root", "only-other-profile"].includes(kind)) {
      m.begin(g2, "report.txt");
      const target = join(downloads, g2);
      const other = kind === "only-other-profile" ? join(a, g2) : (kind === "duplicate-in-root" ? join(a, g2) : join(b, g2));
      if (kind !== "only-other-profile") writeFileSync(target, "B-content");
      writeFileSync(other, kind === "only-other-profile" ? "A-from-other-profile" : "A-content");
      m.progress({ guid: g2, state: "completed", receivedBytes: 9, totalBytes: 9 });
      await m.queue;
      const reopened = await managerFor(version, dir, save);
      try { selection = readFileSync(reopened.sourceFile(g2), "utf8"); } catch (e) { selection = "refused"; }
      try { discarded = reopened.discard(g2)?.ok === true; } catch {}
      const keptOther = existsSync(other), keptTarget = existsSync(target);
      ok = kind === "only-other-profile"
        ? selection === "refused" && keptOther
        : selection === "refused" && !discarded && keptOther && keptTarget;
      detail = JSON.stringify({ keptOther, keptTarget });
    } else if (kind === "swap-cancel") {
      for (const order of [["A", "B"], ["B", "A"]]) {
        const local = mkdtempSync(join(dir, "swap-"));
        const mm = await managerFor(version, local, save);
        const dd = join(local, "Downloads"); mkdirSync(dd, { recursive: true });
        const gx = guid(11), gy = guid(12);
        mm.begin(gx, order[0] + ".bin"); mm.begin(gy, order[1] + ".bin");
        writeFileSync(join(dd, gx), order[0]); writeFileSync(join(dd, gy), order[1]);
        mm.progress({ guid: gx, state: "completed", receivedBytes: 1, totalBytes: 1 });
        mm.progress({ guid: gy, state: "canceled" });
        await mm.queue;
        const records = Object.fromEntries([...mm.records.values()].map(r => [r.name, r.state]));
        if (records[order[0] + ".bin"] !== "saving" && records[order[0] + ".bin"] !== "saved") ok = false;
        else ok = true;
      }
      selection = "swap-checked";
    } else if (kind === "restart-retry") {
      const failing = async () => ({ ok: false, error: "simulated save failure" });
      let mm = await managerFor(version, dir, failing);
      mm.begin(g1, "retry.bin");
      writeFileSync(join(downloads, g1), "retry-content");
      mm.progress({ guid: g1, state: "completed", receivedBytes: 12, totalBytes: 12 });
      await mm.queue;
      hash.before = createHash("sha256").update(readFileSync(join(downloads, g1))).digest("hex");
      mm = await managerFor(version, dir, save);
      hash.after = createHash("sha256").update(readFileSync(join(downloads, g1))).digest("hex");
      const record = mm.records.get(g1);
      const retryable = record?.retryable === true;
      mm.retry(g1); await mm.queue;
      const saved = mm.records.get(g1)?.state === "saved";
      ok = hash.before === hash.after && retryable && saved;
      selection = saved ? "saved-after-retry" : "not-saved";
    } else if (kind === "ambiguous-150-plus-151") {
      for (let i = 1; i <= 151; i++) {
        const id = guid(100 + i);
        m.begin(id, `ambiguous-${i}.bin`);
        writeFileSync(join(i % 2 ? a : b, id), `candidate-${i}`);
        if (i % 3 === 0) writeFileSync(join(downloads, id), `root-candidate-${i}`);
        m.progress({ guid: id, state: "completed", receivedBytes: 1, totalBytes: 1 });
      }
      await m.queue;
      const reopened = await managerFor(version, dir, save);
      let autoSelected = 0, discardAccepted = 0;
      for (let i = 1; i <= 151; i++) {
        const id = guid(100 + i);
        try { reopened.sourceFile(id); autoSelected++; } catch {}
        try { if (reopened.discard(id)?.ok) discardAccepted++; } catch {}
      }
      ok = autoSelected === 0 && discardAccepted === 0;
      selection = `auto=${autoSelected},discard=${discardAccepted}`;
      detail = "records=" + reopened.records.size;
    } else if (kind === "empty-list-not-delete") {
      m.begin(g1, "keep.bin");
      writeFileSync(join(downloads, g1), "keep");
      m.progress({ guid: g1, state: "canceled" });
      const snap = m.snapshot();
      ok = snap.length > 0 && snap[0].state === "canceled" && existsSync(join(downloads, g1));
      selection = JSON.stringify(snap[0] || null);
    }
    const srcHash = createHash("sha256").update(readFileSync(join(ROOT, "line-files/evidence/source-snapshots", version, "browser-downloads.mjs"))).digest("hex");
    return { version, kind, seed, ok, selection, discarded, detail, hash, calls: calls.length, clock: "2026-12-18T00:00:00Z", source_sha256: srcHash };
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

class DownloadManagerWrap {
  constructor(m, id) { this.m = m; this.id = id; }
  read() { try { return readFileSync(this.m.sourceFile(this.id), "utf8"); } catch { return "refused"; } }
}

for (const version of versions) {
  const results = [];
  for (const kind of ["same-name-distinct-content", "duplicate-in-profiles", "duplicate-in-root", "only-other-profile", "swap-cancel", "restart-retry", "ambiguous-150-plus-151", "empty-list-not-delete"]) {
    for (const seed of seeds) results.push(await scenario(version, kind, seed));
  }
  writeFileSync(join(OUT, `B-${version}.jsonl`), results.map(r => JSON.stringify(r)).join("\n") + "\n");
  const failed = results.filter(r => !r.ok);
  all.push({ version, total: results.length, passed: results.length - failed.length, failed: failed.length, fail_kinds: [...new Set(failed.map(r => r.kind))] });
}
writeFileSync(join(OUT, "B-summary.json"), JSON.stringify(all, null, 2));
console.log(JSON.stringify(all, null, 2));
