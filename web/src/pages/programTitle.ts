import { useQuery } from '@tanstack/react-query';
import { useApi } from '../api/context';
import { readSpec, useProgramIds, usePrograms, type ProgramSpec } from '../api/queries';
import { readData } from '../api/result';
import { goalTitle } from '../lib/sentences';
import { readableName } from '../lib/words';

export function titlePrograms(programs: { id: string; spec: ProgramSpec }[]): Map<string, string> {
  const goals = programs.map((p) => goalTitle(p.spec));
  return new Map(programs.map((p, i) => {
    const shared = goals.filter((g) => g === goals[i]).length > 1;
    return [p.id, shared ? `${goals[i]}: ${readableName(p.id)}` : goals[i]];
  }));
}

export function findPlanId(spec: ProgramSpec): string | undefined {
  return (spec.actions ?? []).map((a) => a.arguments?.plan_id).find((id): id is string => Boolean(id));
}

export function usePlanTitle(spec: ProgramSpec): ProgramSpec {
  const api = useApi();
  const planId = spec.title ? undefined : findPlanId(spec);
  const dataset = spec.dataset ?? '';
  const plans = useQuery({
    queryKey: ['plan-titles', dataset],
    enabled: Boolean(planId && dataset),
    staleTime: 300_000,
    queryFn: async () => readData(await api.GET('/datasets/{id}/proposals', { params: { path: { id: dataset } } })),
  });
  const title = plans.data?.business?.find((b) => b.id === planId && b.state === 'accepted')?.title;
  return title ? { ...spec, title } : spec;
}

export function useProgramTitle(id: string, spec: ProgramSpec): string {
  const titled = usePlanTitle(spec);
  const { ids } = useProgramIds();
  const loaded = usePrograms(ids).flatMap((q) => (q.data ? [{ id: q.data.id, spec: readSpec(q.data.specYaml) }] : []));
  const all = loaded.some((p) => p.id === id) ? loaded.map((p) => (p.id === id ? { id, spec: titled } : p)) : [...loaded, { id, spec: titled }];
  return titlePrograms(all).get(id) ?? goalTitle(titled);
}
