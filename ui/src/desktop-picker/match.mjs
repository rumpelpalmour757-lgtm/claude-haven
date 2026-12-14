// Literal substring filtering by label or code only.
export function matchRows(rows, query) {
  if (!Array.isArray(rows)) return [];
  const needle = typeof query === "string" ? query.trim().toLowerCase() : "";
  if (!needle) return rows.slice();
  return rows.filter(row => {
    const label = typeof row?.label === "string" ? row.label.toLowerCase() : "";
    const code = row?.code == null ? "" : String(row.code).toLowerCase();
    return label.includes(needle) || code.includes(needle);
  });
}
