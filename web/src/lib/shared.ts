import { useQueries } from '@tanstack/react-query';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { useMyUnits } from '../pages/org/orgQueries';

export type Grant = components['schemas']['Grant'];

export function sharedWords(g: Grant): string {
  return `Shared by ${g.ownerUnitName ?? 'another unit'}, ${g.level === 'use' ? 'read and use' : 'read only'}, until ${g.expires.slice(0, 10)}`;
}

export function pickLive(grants: Grant[], kind: string, now: number, reach: Set<string>): Map<string, Grant> {
  const out = new Map<string, Grant>();
  for (const g of grants) {
    if (g.kind === kind && Date.parse(g.expires) > now && !reach.has(g.ownerUnit ?? '')) out.set(g.id, g);
  }
  return out;
}

export function useSharedWithMe(kind = 'dataset'): Map<string, Grant> {
  const api = useApi();
  const units = (useMyUnits().data?.units ?? []).filter((u) => u.inReach);
  const lists = useQueries({
    queries: units.map((u) => ({
      queryKey: ['org', 'received', u.id],
      queryFn: async () => readData(await api.GET('/org/units/{id}/received', { params: { path: { id: u.id } } })),
      retry: false,
      staleTime: 60_000,
    })),
  });
  return pickLive(lists.flatMap((q) => q.data?.items ?? []), kind, Date.now(), new Set(units.map((u) => u.id)));
}
