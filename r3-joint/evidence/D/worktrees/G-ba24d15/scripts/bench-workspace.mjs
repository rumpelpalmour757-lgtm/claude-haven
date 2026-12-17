// From the root: node scripts/bench-workspace.mjs <baseline-sha>
// Chromium uses this same workload with localStorage via bench-chromium.py.
// Timings exclude fixtures, comparisons, React reconciliation and painting.
export function benchmark(size, versions, storage) {
  const tabs = Array.from({ length: size }, (_, i) => ({ kind: "web", id: "web-" + (i + 10000) }));
  const saved = { order: tabs.map(tab => tab.id) };
  let seed = 24301;
  for (let i = size - 1; i > 0; i--) {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    const j = seed % (i + 1);
    [tabs[i], tabs[j]] = [tabs[j], tabs[i]];
    if (i % 17 === 0) saved[tabs[i].id] = { pinned: true };
  }
  const keys = tabs.map((_, i) => "projects/" + JSON.stringify(["work", "/project-" + i]));
  const value = JSON.stringify({ icon: "book", color: "blue" });
  if (storage) {
    // Only called with a fresh in-memory browser context.
    storage.clear();
    for (const key of keys) storage.setItem(key, value);
  } else {
    storage = { length: size, key: i => keys[i], getItem: k => k === "projects" ? null : value };
  }
  const workloads = {
    tabs: m => m.orderedTabs(tabs, saved),
    appearances: m => m.readProjectAppearances("projects", storage),
  };
  return Object.entries(workloads).map(([name, run]) => {
    const samples = [[], []], results = [];
    const repeat = size === 16 ? 100 : size === 128 ? 8 : 1;
    for (let round = 0; round < 13; round++) {
      for (const k of round % 2 ? [1, 0] : [0, 1]) {
        const module = versions[k];
        let result;
        const start = performance.now();
        for (let j = 0; j < repeat; j++) result = run(module);
        const elapsed = (performance.now() - start) / repeat;
        if (round >= 2) samples[k].push(elapsed);
        results[k] = JSON.stringify(result);
      }
      if (results[0] !== results[1]) throw Error("Output mismatch: " + name + " " + size);
    }
    const [before, after] = samples.map(times => times.sort((a, b) => a - b));
    return { name, size, medianMs: [before[5], after[5]], p90Ms: [before[9], after[9]],
      speedup: before[5] / after[5], samples };
  });
}

if (typeof window === "undefined" && import.meta.main) {
  const { execFileSync } = await import("node:child_process");
  const ref = process.argv[2];
  if (!/^[a-f0-9]{7,40}$/.test(ref)) throw Error("Pass a baseline commit SHA");
  const previous = execFileSync("git", ["show", ref + ":ui/src/workspace-state.mjs"]);
  const versions = [await import("data:text/javascript;base64," + previous.toString("base64")),
    await import("../ui/src/workspace-state.mjs")];
  for (const size of [16, 128, 512, 1024, 2048])
    for (const result of benchmark(size, versions)) console.log(JSON.stringify(result));
}
