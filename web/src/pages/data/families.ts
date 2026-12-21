import { familyName, nameCase } from '../../lib/words';

export interface FamilyGroup<T> {
  main: string | null;
  name?: string;
  members: T[];
}

interface ProgramLink {
  dataset: string;
  joins?: Record<string, string>;
}

interface Placed {
  id: string;
  family?: { id: string; name: string };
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

function addPlaced<T extends Placed>(datasets: T[], families: Map<string, Set<string>>, names: Map<string, string>): void {
  for (const d of datasets) {
    if (!d.family) continue;
    const members = families.get(d.family.id) ?? new Set([d.family.id]);
    members.add(d.id);
    families.set(d.family.id, members);
    names.set(d.family.id, d.family.name);
  }
}

export function groupFamilies<T extends Placed>(datasets: T[], programs: ProgramLink[]): FamilyGroup<T>[] {
  const byId = new Map(datasets.map((d) => [d.id, d]));
  const names = new Map<string, string>();
  const families = collectFamilies(programs);
  addPlaced(datasets, families, names);
  const placed = new Set<string>();
  const groups: FamilyGroup<T>[] = [];
  const ordered = [...families].sort(([a, x], [b, y]) => Number(names.has(b)) - Number(names.has(a)) || y.size - x.size || a.localeCompare(b));
  for (const [main, members] of ordered) {
    if (!byId.has(main) || placed.has(main)) continue;
    const rows = [main, ...[...members].filter((m) => m !== main && !placed.has(m))].map((m) => byId.get(m)).filter((d): d is T => d !== undefined);
    rows.forEach((d) => placed.add(d.id));
    groups.push({ main, name: names.get(main), members: rows });
  }
  const other = datasets.filter((d) => !placed.has(d.id));
  return other.length > 0 ? [...groups, { main: null, members: other }] : groups;
}

export function findFamily<T extends Placed>(groups: FamilyGroup<T>[], id: string): FamilyGroup<T> | undefined {
  return groups.find((g) => g.main !== null && g.members.some((m) => m.id === id));
}

/** listPlaces is one entry per family the Data page lists: a family's main table, or each table of Other data. */
export function listPlaces<T extends Placed>(groups: FamilyGroup<T>[]): { id: string; label: string }[] {
  return groups.flatMap((g) => (g.main ? [{ id: g.main, label: nameCase(g.name ?? familyName(g.main)) }] : g.members.map((d) => ({ id: d.id, label: familyName(d.id) }))));
}
