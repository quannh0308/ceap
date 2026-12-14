export interface FamilyGroup<T> {
  main: string | null;
  members: T[];
}

interface ProgramLink {
  dataset: string;
  joins?: Record<string, string>;
}

function collectFamilies(programs: ProgramLink[]): Map<string, Set<string>> {
  const families = new Map<string, Set<string>>();
  for (const p of programs) {
    const members = families.get(p.dataset) ?? new Set([p.dataset]);
    Object.values(p.joins ?? {}).forEach((d) => members.add(d));
    families.set(p.dataset, members);
  }
  return families;
}

export function groupFamilies<T extends { id: string }>(datasets: T[], programs: ProgramLink[]): FamilyGroup<T>[] {
  const byId = new Map(datasets.map((d) => [d.id, d]));
  const placed = new Set<string>();
  const groups: FamilyGroup<T>[] = [];
  for (const [main, members] of [...collectFamilies(programs)].sort(([a], [b]) => a.localeCompare(b))) {
    if (!byId.has(main) || placed.has(main)) continue;
    const rows = [main, ...[...members].filter((m) => m !== main && !placed.has(m))].map((m) => byId.get(m)).filter((d): d is T => d !== undefined);
    rows.forEach((d) => placed.add(d.id));
    groups.push({ main, members: rows });
  }
  const other = datasets.filter((d) => !placed.has(d.id));
  return other.length > 0 ? [...groups, { main: null, members: other }] : groups;
}
