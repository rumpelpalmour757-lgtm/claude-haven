import assert from "node:assert/strict";
import test from "node:test";
import {
  mergeTabs, mergeBrowserTabs, orderedProjects, orderedTabs, persistProjectAppearance,
  projectName, readProjectAppearances, setProjectAppearance,
} from "./workspace-state.mjs";
import { indexProjectSessions, previewSessionRows, projectSessionRows } from "./session-order.mjs";

// Fixed streams keep every failing example reproducible on the next run.
function generator(seed) {
  return n => {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    return Math.floor(seed * n / 2 ** 32);
  };
}
const sequence = (length, make) => Array.from({ length }, (_, i) => make(i));

test("pins partition a stable permutation even with repeated and stale saved ids", () => {
  assert.deepEqual(orderedProjects(["c","b","a"], ["a","a","b"]), ["a","b","c"]);
  const random = generator(163);
  for (let i = 0; i < 500; i++) {
    const ids = sequence(random(32), k => "id-" + k);
    const order = sequence(random(50), () => "id-" + random(36));
    const pins = ids.filter(() => random(3) === 1);
    const saved = { order, ...Object.fromEntries(pins.map(id => [id, { pinned: true }])) };
    // Independent oracle, built without comparing rank numbers.
    const all = [...new Set([...order.filter(id => ids.includes(id)), ...ids])];
    const expected = [...all.filter(id => pins.includes(id)), ...all.filter(id => !pins.includes(id))];
    Object.freeze(ids);
    Object.freeze(order);
    const actual = orderedProjects(ids, order, pins);
    assert.deepEqual(actual, expected);
    assert.deepEqual(orderedProjects(actual, order, pins), actual);
    assert.deepEqual(orderedTabs(ids.map(id => ({ id })), saved).map(tab => tab.id), expected);
  }
});

test("merging snapshots is idempotent and never loses terminals during browser refresh", () => {
  const random = generator(24);
  for (let i = 0; i < 400; i++) {
    const previous = sequence(random(12), id => ({ id, kind: random(3) ? "web" : "terminal", v: 0 }));
    const incoming = sequence(random(24), () => ({ id: random(17), kind: "web", v: random(3) }));
    const original = structuredClone([previous, incoming]);
    for (const merge of [mergeTabs, mergeBrowserTabs]) {
      const keep = tab => merge === mergeBrowserTabs && tab.kind === "terminal";
      const kept = previous.filter(tab => keep(tab) || incoming.some(x => x.id === tab.id));
      const ids = [...new Set([...kept, ...incoming].map(t => t.id))];
      const next = merge(previous, incoming);
      assert.deepEqual(next.map(t => t.id), ids);
      for (const tab of next) {
        const old = previous.find(t => t.id === tab.id);
        if (old && keep(old)) assert.equal(tab, old);
        else assert.deepEqual(tab, incoming.findLast(t => t.id === tab.id));
      }
      assert.equal(merge(next, structuredClone(incoming)), next);
    }
    assert.deepEqual([previous, incoming], original);
  }
});

test("group indexing matches direct folder selection, including shared and removed folders", () => {
  const random = generator(102);
  const path = () => "/p" + random(12);
  for (let i = 0; i < 300; i++) {
    const projects = sequence(random(10), k => "/p" + k);
    const groups = sequence(random(12), i => ({ workspace: path(), name: "G" + i, folders: sequence(random(6), path) }));
    const tabs = sequence(random(24), id => ({ id: "t" + id, kind: random(3) ? "terminal" : "web", workspace: path() }));
    const history = sequence(random(36), k => ({ id: "h" + k, workspace: path(), claudeAccountNumber: k + 1 }));
    const { byPath, unassigned } = indexProjectSessions(tabs, history, projects, groups);
    const owned = new Set();
    for (const p of projects) {
      const folders = groups.find(g => g.workspace === p)?.folders || [p];
      const matches = item => folders.includes(item.workspace);
      const group = byPath.get(p);
      const terminals = tabs.filter(t => t.kind === "terminal" && matches(t));
      terminals.forEach(t => owned.add(t));
      assert.deepEqual(group.terminals, terminals);
      assert.deepEqual(group.history, history.filter(matches));
      assert.equal(projectName(p, group.nameGroup ? [group.nameGroup] : []), projectName(p, groups));
      const rows = projectSessionRows(group.terminals, group.history, {}, undefined, new Map());
      const active = rows.at(-1)?.id;
      assert.deepEqual(previewSessionRows(rows, active, false), rows.filter((r,j) => j < 5 || r.id === active));
      for (const row of rows) if (row.historySession)
        assert.equal(row.claudeAccountNumber, row.historySession.claudeAccountNumber);
    }
    assert.deepEqual(unassigned, tabs.filter(t => t.kind === "terminal" && !owned.has(t)));
  }
});

test("separate windows can update/reset markers without changing other scopes or old settings", () => {
  const random = generator(97);
  const legacy = { a: { shared: { color: "blue" } }, b: { shared: { icon: "book" } } };
  const entries = new Map([["key", JSON.stringify(legacy)], ["key/broken", "x"], ["key2/[]", "y"]]);
  const storage = {
    get length() { return entries.size; }, key: i => [...entries.keys()][i],
    getItem: key => entries.get(key) ?? null, setItem: (k,v) => entries.set(k,v), removeItem: k => entries.delete(k),
  };
  const model = structuredClone(legacy);
  for (let i = 0; i < 400; i++) {
    const scope = ["a","b","constructor"][random(3)];
    const path = ["shared","toString","/x/y","__proto__","中文"][random(5)];
    const value = [{ color: "blue", icon: "star" }, { icon: "book" }, { color: "unknown" }, {}][random(4)];
    persistProjectAppearance("key", scope, path, value, storage);
    const prev = Object.hasOwn(model, scope) ? model[scope] : {};
    model[scope] = setProjectAppearance(Object.freeze(prev), path, value);
    const read = readProjectAppearances("key", storage);
    for (const key of Object.keys(model))
      assert.deepEqual(Object.hasOwn(read, key) ? read[key] : {}, model[key]);
    assert.equal(entries.get("key"), JSON.stringify(legacy));
  }
});
