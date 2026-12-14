// Keep an open dialogue tied to the connection and catalog it was drawn from.
// A previous selection is a hint only. The visible pane owns "current".
const validID = (id) => typeof id === "string" && /^(default|[0-9a-f]{24})$/.test(id);

function checked(snapshot) {
  if (!snapshot || !/^[0-9a-f]{64}$/.test(snapshot.revision) || !Array.isArray(snapshot.rows))
    throw Error("Invalid desktop catalog");
  const seen = new Set();
  for (const row of snapshot.rows) {
    if (!validID(row?.id) || seen.has(row.id) || typeof row.label !== "string" ||
        !Number.isSafeInteger(row.number) || row.number < 0)
      throw Error("Invalid desktop row");
    seen.add(row.id);
  }
  if (snapshot.last !== undefined && !seen.has(snapshot.last)) throw Error("Unknown last desktop");
  return snapshot;
}

export function desktopSource({ call, current, present, tr, delay, check }) {
  const path = "/desktop-picker";
  let catalog;
  let load = 0;
  function display(data, active) {
    return {
      current: data.rows.some(row => row.id === active) ? active : null,
      rows: data.rows.map(row => {
        const primary = row.id === "default";
        const code = row.number ? String(row.number).padStart(2, "0") : primary ? "D" : "…";
        const label = row.label === "默认 Desktop" ? tr("默认 Desktop")
          : row.label === "待登录 Desktop" ? tr("Desktop 待登录") : row.label;
        const detail = [
          primary ? tr("默认") : row.number ? "#" + code : tr("等待登录"),
          row.id === data.last ? tr("上次使用") : "",
        ].filter(Boolean).join(" · ");
        return { id: row.id, label: label || "Desktop", code, detail, disabled: false };
      }),
    };
  }
  return {
    async read() {
      const sequence = ++load;
      check();
      const data = checked(await call(path));
      check();
      if (sequence === load) catalog = data;
      return display(data, current());
    },
    async open(id) {
      check();
      if (!catalog?.rows.some(row => row.id === id)) throw Error("Unknown desktop");
      let job = await call(path + "/" + id, { revision: catalog.revision });
      const jobID = job?.id;
      if (typeof jobID !== "string" || !/^[a-f0-9]{12}$/.test(jobID)) throw Error("Invalid launch");
      for (;;) {
        check();
        if (job?.id !== jobID || job.target !== id || job.error || job.canceled || job.superseded_by)
          throw Error(job?.error || "Desktop launch not confirmed");
        if (job.running === false) break;
        if (job.running !== true) throw Error("Unknown launch state");
        await delay(450);
        check();
        job = await call("/agent/jobs/" + jobID);
      }
      const saved = checked(await call(path));
      check();
      if (saved.last !== id) throw Error("Selection changed");
      const picked = saved.rows.find(row => row.id === id);
      catalog = saved;
      present(picked);
      return display(saved, picked.id);
    },
  };
}
