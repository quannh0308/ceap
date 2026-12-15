import { readSpec, useProgramIds, usePrograms, type ProgramSpec } from '../api/queries';
import { goalTitle } from '../lib/sentences';
import { readableName } from '../lib/words';

export function titlePrograms(programs: { id: string; spec: ProgramSpec }[]): Map<string, string> {
  const goals = programs.map((p) => goalTitle(p.spec));
  return new Map(programs.map((p, i) => {
    const shared = goals.filter((g) => g === goals[i]).length > 1;
    return [p.id, shared ? `${goals[i]}: ${readableName(p.id)}` : goals[i]];
  }));
}

export function useProgramTitle(id: string, spec: ProgramSpec): string {
  const { ids } = useProgramIds();
  const loaded = usePrograms(ids).flatMap((q) => (q.data ? [{ id: q.data.id, spec: readSpec(q.data.specYaml) }] : []));
  const all = loaded.some((p) => p.id === id) ? loaded : [...loaded, { id, spec }];
  return titlePrograms(all).get(id) ?? goalTitle(spec);
}
