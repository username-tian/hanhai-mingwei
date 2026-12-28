// A successful upload has one distinct usable record per submitted file.
export function completeUpload<T>(value: T | T[], count: number): T[] | null {
  const rows = Array.isArray(value) ? value : [value];
  if (!count || rows.length !== count) return null;
  const ids = new Set<string>();
  for (const row of rows) {
    const id = (row as { id?: unknown } | null)?.id;
    if (typeof id !== 'string' || !id.trim() || ids.has(id.trim())) return null;
    ids.add(id.trim());
  }
  return rows;
}
