import { Link } from 'react-router-dom';
import { useApps } from '../api/queries';
import type { components } from '../api/schema';
import { Banner } from '../ui/Surfaces';

type AppSummary = components['schemas']['AppSummary'];

const DEFAULT_APP_PAGES: Record<string, string> = { 'data-insights': 'on Columns and checks', 'anomaly-watch': 'on Quality' };

export const DEFAULT_APP_CARDS: Record<string, string> = {
  'data-insights': 'the column charts and the built-in checks (empty values, duplicate keys, negative amounts, odd codes, freshness, busy days)',
  'anomaly-watch': 'the learned scan that points out rows unlike the rest',
};

export function listDisabledDefaults(apps: AppSummary[]): AppSummary[] {
  return apps.filter((a) => a.disabled && DEFAULT_APP_CARDS[a.id] !== undefined);
}

export function useDisabledDefaults(): AppSummary[] {
  const apps = useApps();
  return listDisabledDefaults(apps.data?.items ?? []);
}

export function DefaultAppNotes({ apps }: { apps: AppSummary[] }) {
  return (
    <>
      {apps.map((a) => (
        <Banner key={a.id} tone="warning" icon="apps" action={<Link to={`/apps/${a.id}`}>Open the app</Link>}>
          {a.id === 'data-insights' ? 'Data insights' : 'Anomaly watch'} is turned off, so CEAP no longer shows {DEFAULT_APP_CARDS[a.id]} {DEFAULT_APP_PAGES[a.id]}. Install it again from Apps to bring them back.
        </Banner>
      ))}
    </>
  );
}
