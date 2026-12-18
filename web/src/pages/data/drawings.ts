import { useApps } from '../../api/queries';

export const DRAWINGS_APP = 'drawings';

/** useDrawingsOn reads the drawings app's install state from GET /apps: on unless an admin turned the default app off. */
export function useDrawingsOn(): boolean {
  const apps = useApps().data?.items ?? [];
  return !apps.some((a) => a.id === DRAWINGS_APP && a.disabled);
}
