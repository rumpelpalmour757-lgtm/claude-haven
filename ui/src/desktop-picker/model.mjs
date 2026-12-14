// UI state only. The host is the sole authority on which item is open.
export function createModel(source) {
  let data = { rows: [], current: null, choice: null, busy: false, loading: false, problem: "" };
  let epoch = 0;
  const listeners = new Set();
  function publish(update) {
    data = { ...data, ...update };
    for (const notify of listeners) notify();
  }
  function apply(snapshot, choice) {
    const rows = snapshot?.rows;
    if (!Array.isArray(rows) || !rows.every(r => typeof r?.id === "string" && r.id && typeof r.label === "string"))
      throw Error("Unexpected list");
    const ids = new Set(rows.map(r => r.id));
    if (ids.size !== rows.length || (snapshot.current !== null && !ids.has(snapshot.current)))
      throw Error("Invalid identity");
    const selected = rows.find(r => r.id === choice && !r.disabled);
    publish({ rows, current: snapshot.current, choice: selected?.id ?? null, problem: "", loading:false, busy:false });
  }
  async function refresh() {
    if (data.busy) return false;
    const stamp = ++epoch;
    publish({ loading:true, problem:"" });
    try {
      const next = await source.read();
      if (stamp !== epoch) return false;
      apply(next, data.choice);
      return true;
    } catch {
      if (stamp === epoch) publish({ loading:false, problem:"read" });
      return false;
    }
  }
  function select(id) {
    if (data.busy || !data.rows.some(r => r.id === id && !r.disabled)) return false;
    publish({ choice:id, problem:data.problem === "open" ? "" : data.problem });
    return true;
  }
  async function open() {
    const id = data.choice;
    if (data.busy || data.loading || data.problem === "read" || id === data.current ||
        !data.rows.some(r => r.id === id && !r.disabled)) return false;
    const stamp = ++epoch;
    publish({busy:true, problem:""});
    try {
      const next = await source.open(id);
      if (stamp !== epoch) return false;
      if (next.current !== id) throw Error("No matching confirmation");
      apply(next, null);
      return true;
    } catch {
      if (stamp === epoch) publish({ busy:false, problem:"open" });
      return false;
    }
  }
  return {
    get: () => data,
    subscribe(fn) { listeners.add(fn); return () => listeners.delete(fn); },
    refresh, select, open,
    detach() { epoch++; listeners.clear(); }
  };
}
