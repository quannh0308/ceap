import { useQuery } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';

export type Unit = components['schemas']['Unit'];
export type UnitRollup = components['schemas']['UnitRollup'];
export type ObjectOwner = components['schemas']['ObjectOwner'];

export function useMyUnits() {
  const api = useApi();
  return useQuery({ queryKey: ['org', 'me'], queryFn: async () => readData(await api.GET('/me/units')), retry: false, staleTime: 60_000 });
}

export function useOrgTree() {
  const api = useApi();
  return useQuery({ queryKey: ['org', 'tree'], queryFn: async () => readData(await api.GET('/org/tree')), retry: false, staleTime: 60_000 });
}

export function useObjectOwner(kind: string, id: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['owner', kind, id],
    queryFn: async () => readData(await api.GET('/objects/{kind}/{id}/owner', { params: { path: { kind, id } } })),
    retry: false,
    enabled: id !== '',
    staleTime: 60_000,
  });
}

export function namesOf(units: Unit[], unit: Unit): string[] {
  const byId = new Map(units.map((u) => [u.id, u.name]));
  return unit.path.map((id) => byId.get(id) ?? id);
}

export function hasChildren(units: Unit[], id: string): boolean {
  return units.some((u) => u.parent === id && u.inReach);
}

export function topInReach(units: Unit[]): Unit[] {
  const reach = new Set(units.filter((u) => u.inReach).map((u) => u.id));
  return units.filter((u) => u.inReach && !(u.parent && reach.has(u.parent)));
}
