import { useCallback } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { useMyUnits, type Unit } from '../pages/org/orgQueries';

const UNIT_KEY = 'ceap.unit';
const UNIT_ID = /^u_[a-z0-9_]{1,37}$/;

export function readUnitParam(search: string): string | undefined {
  const fromUrl = new URLSearchParams(search).get('unit');
  if (fromUrl !== null) return UNIT_ID.test(fromUrl) ? fromUrl : undefined;
  const kept = window.sessionStorage.getItem(UNIT_KEY);
  return kept && UNIT_ID.test(kept) ? kept : undefined;
}

export function inReach(units: Unit[] | undefined, unit?: string): boolean {
  return !unit || !units || units.some((u) => u.id === unit && u.inReach);
}

export function useAskedUnit(): string | undefined {
  return readUnitParam(useLocation().search);
}

export function useUnit(): string | undefined {
  const asked = useAskedUnit();
  const units = useMyUnits().data?.units;
  return inReach(units, asked) ? asked : undefined;
}

export function withUnit(to: string, unit?: string): string {
  if (!unit) return to;
  const [path, query = ''] = to.split('?');
  const params = new URLSearchParams(query);
  params.set('unit', unit);
  return `${path}?${params.toString()}`;
}

export function useSetUnit(): (unit?: string) => void {
  const { pathname, search } = useLocation();
  const go = useNavigate();
  return useCallback((unit?: string) => {
    const params = new URLSearchParams(search);
    if (unit) {
      params.set('unit', unit);
      window.sessionStorage.setItem(UNIT_KEY, unit);
    } else {
      params.delete('unit');
      window.sessionStorage.removeItem(UNIT_KEY);
    }
    const query = params.toString();
    go(query ? `${pathname}?${query}` : pathname);
  }, [pathname, search, go]);
}

export function unitQuery(unit?: string): { unit?: string } {
  return unit ? { unit } : {};
}
