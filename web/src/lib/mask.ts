export type Cell = string | number | boolean | null;
export type Row = Record<string, Cell>;

export const MASK = '•••• hidden PII';

export function maskPiiCells(rows: Row[], pii: string[]): Row[] {
  const hidden = new Set(pii);
  return rows.map((row) => Object.fromEntries(Object.entries(row).map(([key, value]) => [key, hidden.has(key) ? MASK : value])));
}
