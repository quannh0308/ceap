import { useCallback, useEffect, useRef } from 'react';
import { useIsFetching } from '@tanstack/react-query';
import { useLocation } from 'react-router-dom';
import { useApi, useAppConfig } from '../../api/context';

/** SLOW_PAGE_MS is the time to idle over which a family page is slow and CEAP records it as its own quality issue. */
export const SLOW_PAGE_MS = 5000;

const PAGES = ['summary', 'pipeline', 'products', 'customers', 'quality', 'actions', 'brain', 'recipes', 'recipes/recipe', 'brief', 'proposals',
  'details/tables', 'details/columns', 'details/adds', 'models/forecast', 'models/segments', 'models/anomalies', 'models/changes', 'models/ideas'];

/** pageRoute names a family page by its route from the web's own route list, never by an id: a recipe page is
 * "recipes/recipe". A path the list does not hold has no name. */
export function pageRoute(rest: string): string | undefined {
  const parts = rest.split('?')[0].split('/').filter(Boolean);
  let name = parts.length === 0 ? 'summary' : parts[0];
  if (parts[0] === 'details' || parts[0] === 'models') name = parts.slice(0, 2).join('/');
  if (parts[0] === 'recipes' && parts.length > 1) name = 'recipes/recipe';
  return PAGES.includes(name) ? name : undefined;
}

/** pageTimingBody is all a slow page report carries: the route name and the time, nothing else. */
export function pageTimingBody(page: string, ms: number): { page: string; ms: number } {
  return { page, ms: Math.min(Math.round(ms), 600000) };
}

/** GLOBAL_PAGES are the pages outside any family that time themselves, by their route name. */
const GLOBAL_PAGES: Record<string, string> = { '': 'home', data: 'data', programs: 'programs', reports: 'reports', models: 'models', apps: 'apps', settings: 'settings', audit: 'audit' };

/** globalRoute names a page outside any family by its first path part; a family page or a deeper page has none. */
export function globalRoute(pathname: string): string | undefined {
  const parts = pathname.split('?')[0].split('/').filter(Boolean);
  if (parts.length > 1) return undefined;
  return GLOBAL_PAGES[parts[0] ?? ''];
}

/** usePageClock times each page from its navigation until no read is running, side menu reads included, and calls
 * report once when it took longer than SLOW_PAGE_MS. */
function usePageClock(report: (pathname: string, ms: number) => void) {
  const demo = useAppConfig().demo;
  const { pathname } = useLocation();
  const fetching = useIsFetching();
  const load = useRef({ path: '', start: 0, busy: false, sent: false });
  useEffect(() => {
    load.current = { path: pathname, start: performance.now(), busy: false, sent: false };
  }, [pathname]);
  useEffect(() => {
    const l = load.current;
    if (fetching > 0) {
      l.busy = true;
      return;
    }
    if (!l.busy || l.sent || demo) return;
    l.sent = true;
    const ms = performance.now() - l.start;
    if (ms > SLOW_PAGE_MS) report(pathname, ms);
  }, [fetching, pathname, demo, report]);
}

/** usePageTiming reports a slow family page, so it shows on the family's Quality page. */
export function usePageTiming(id: string) {
  const api = useApi();
  usePageClock(useCallback((pathname: string, ms: number) => {
    const page = pageRoute(pathname.slice(`/data/${id}`.length));
    if (page) void api.POST('/families/{id}/page-timings', { params: { path: { id } }, body: pageTimingBody(page, ms) }).catch(() => undefined);
  }, [api, id]));
}

/** useGlobalPageTiming reports a slow page outside any family, such as Home or Models, so it shows on Home. */
export function useGlobalPageTiming() {
  const api = useApi();
  usePageClock(useCallback((pathname: string, ms: number) => {
    const page = globalRoute(pathname);
    if (page) void api.POST('/page-timings', { body: pageTimingBody(page, ms) }).catch(() => undefined);
  }, [api]));
}
