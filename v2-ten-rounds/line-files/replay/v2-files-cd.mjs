// V2 line-files C/D harness: real UploadManager / sendFiles / ProfileBrowser / AccountLoginCookies.
import { createHash, randomUUID } from "node:crypto";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { Readable } from "node:stream";

const ROOT = resolve(process.argv[2] || ".");
const versions = process.argv.slice(3).length ? process.argv.slice(3) : ["G_baseline", "G", "W24", "W25", "W26", "W29", "W32", "main"];
const OUT = join(ROOT, "line-files/evidence/raw/CD");
mkdirSync(OUT, { recursive: true });
const seeds = ["2026121801", "2026121802", "2026121803"];
const sha = data => createHash("sha256").update(data).digest("hex");

async function imports(version) {
  const base = join(ROOT, "line-files/evidence/source-snapshots", version);
  const uploads = await import(pathToFileURL(join(base, "browser-uploads.mjs")).href + `?u=${randomUUID()}`);
  const profiles = await import(pathToFileURL(join(base, "browser-profiles.mjs")).href + `?p=${randomUUID()}`);
  return { uploads, profiles };
}

async function uploadScenario(version, seed) {
  const dir = mkdtempSync(join(tmpdir(), `v2-files-c-${version}-`));
  const { uploads } = await imports(version);
  try {
    const receipts = [false, "failed request receipt", null, { ok: false, error: "error" }, { ok: true, request_id: "another-request" }, { ok: true }];
    const out = [];
    for (const receipt of receipts) {
      const calls = [];
      const manager = new uploads.UploadManager({ directory: dir, cdp: async (method, params, sessionId) => {
        calls.push({ method, params, sessionId });
        return receipt;
      }});
      await manager.opened("tab-1", "session-1", { backendNodeId: 42, mode: "selectMultiple" });
      const id = manager.snapshot()[0].id;
      await manager.receive(id, "a.bin", Readable.from([Buffer.from("A")]));
      await manager.receive(id, "b.bin", Readable.from([Buffer.from("B")]));
      let finish = "accepted";
      try { await manager.finish(id); } catch (error) { finish = "rejected:" + error.message; }
      out.push({ receipt: typeof receipt === "string" ? "string" : JSON.stringify(receipt), finish, cdp_calls: calls.length });
    }
    const ok = out.every(x => x.finish.startsWith("rejected:"));
    return { version, case: "upload-receipt-anomalies", seed, ok, out, clock: "2026-12-18T00:00:00Z" };
  } finally { rmSync(dir, { recursive: true, force: true }); }
}

async function profileScenario(version, kind, seed) {
  const dir = mkdtempSync(join(tmpdir(), `v2-files-d-${version}-`));
  const { profiles } = await imports(version);
  try {
    const cookieDir = join(dir, "cookies"); mkdirSync(cookieDir, { recursive: true });
    const cookieStore = new (await import(pathToFileURL(join(ROOT, "line-files/evidence/source-snapshots", version, "browser-cookies.mjs")).href + `?c=${randomUUID()}`)).AccountLoginCookies(cookieDir);
    const accountA = "a".repeat(24), accountB = "b".repeat(24);
    let calls = [];
    let getCookies = { cookies: [{ name: "sid", value: "A-secret", domain: "example.test", path: "/", secure: true, httpOnly: true, sameSite: "Lax", session: true, size: 8 }] };
    let saveMode = "ok", disposeThrows = false;
    const cdp = async (method, params = {}, sessionId, timeout) => {
      calls.push({ method, params, sessionId, timeout });
      if (method === "Target.createBrowserContext") return { browserContextId: "ctx-" + calls.length };
      if (method === "Target.createTarget") return { targetId: "target-" + calls.length };
      if (method === "Target.attachToTarget") return { sessionId: "session-" + calls.length };
      if (method === "Storage.getCookies") return getCookies;
      if (method === "Target.disposeBrowserContext") { if (disposeThrows) throw new Error("dispose failed for fictional <home>/profile.json"); return {}; }
      return {};
    };
    const manager = new profiles.ProfileBrowser(cdp, cookieStore, { downloadBase: join(dir, "downloads") });
    const id = kind === "secondary" ? accountB : accountA;
    let closeError = null;
    try { await manager.open({ id }, async () => "sid"); } catch (error) { closeError = "open:" + error.message; }
    try {
      if (kind === "save-failure") {
        cookieStore.save = async () => { throw new Error("simulated cookie save failure for fictional <home>/cookies"); };
      } else if (kind === "missing-record") {
        await manager.close("000000000000000000000000");
      }
      await manager.close(id);
    } catch (error) { closeError = error.message; }
    const before = existsSync(join(cookieDir, id)) ? readFileSync(join(cookieDir, id)) : null;
    const restart = new profiles.ProfileBrowser(cdp, cookieStore, { downloadBase: join(dir, "downloads") });
    let restored = [];
    try { restored = await cookieStore.load(id); } catch (error) { restored = ["ERROR:" + error.message]; }
    let ok = false;
    if (kind === "normal") ok = before !== null && restored.length === 1 && restored[0].name === "sid";
    if (kind === "save-failure") ok = closeError === null && before === null && Array.isArray(restored) && restored.length === 0;
    if (kind === "missing-record") ok = closeError === null;
    if (kind === "status-unknown") {
      getCookies = null;
      const err = (() => { throw new Error("synthetic /private/fake/profile path"); })();
    }
    if (kind === "partial-delete") {
      disposeThrows = true;
      const id2 = accountB;
      try { await manager.open({ id: id2 }, async () => "sid"); } catch (error) { closeError = "open2:" + error.message; }
      try { await manager.close(id2); } catch (error) { closeError = "close2:" + error.message; }
      ok = closeError === null;
    }
    return { version, case: kind, seed, ok, closeError, restored: restored.length, before_len: before?.length || 0, calls: calls.length, clock: "2026-12-18T00:00:00Z" };
  } finally { rmSync(dir, { recursive: true, force: true }); }
}

const all = [];
for (const version of versions) {
  const rows = [];
  for (const seed of seeds) {
    rows.push(await uploadScenario(version, seed));
    rows.push(await profileScenario(version, "normal", seed));
    rows.push(await profileScenario(version, "save-failure", seed));
    rows.push(await profileScenario(version, "missing-record", seed));
    rows.push(await profileScenario(version, "partial-delete", seed));
  }
  writeFileSync(join(OUT, `CD-${version}.jsonl`), rows.map(r => JSON.stringify(r)).join("\n") + "\n");
  const failed = rows.filter(r => !r.ok);
  all.push({ version, total: rows.length, passed: rows.length - failed.length, failed: failed.length, fail_cases: [...new Set(failed.map(r => r.case))] });
}
writeFileSync(join(OUT, "CD-summary.json"), JSON.stringify(all, null, 2));
console.log(JSON.stringify(all, null, 2));
