import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { describeProvides, describeRuntime } from '../lib/apps';

type AppSummary = components['schemas']['AppSummary'];

export function useApps() {
  const api = useApi();
  return useQuery({ queryKey: ['apps'], queryFn: async () => readData(await api.GET('/apps')) });
}

function AppCard({ app }: { app: AppSummary }) {
  return (
    <li aria-label={app.id} className="card app-card">
      <h2><Link to={`/apps/${app.id}`}>{app.id}</Link></h2>
      <p>{app.installed ? <span className="pill pill-succeeded">Installed</span> : <span className="pill">Not installed</span>}</p>
      <p>{app.summary}</p>
      <p className="muted">{describeRuntime(app.runtime)}</p>
      <ul className="plain-list">
        {describeProvides(app.provides).map((line) => <li key={line}>{line}</li>)}
      </ul>
    </li>
  );
}

export function AppsPage() {
  const apps = useApps();
  return (
    <section>
      <h1>App Store</h1>
      <p className="help">
        An app adds program templates, ways to ask people, data connectors or other actions to CEAP. Install an app
        here, then enable it for each program that should use it. Installing changes nothing in your programs on its
        own, and only people in the approvers group can install or remove apps.
      </p>
      {apps.isPending && <p className="loading">Loading apps…</p>}
      {apps.isError && <p role="alert">{apps.error.message}</p>}
      {apps.data && apps.data.items.length === 0 && <p className="empty">The catalog has no apps.</p>}
      {apps.data && apps.data.items.length > 0 && (
        <ul aria-label="Apps" className="app-grid">
          {apps.data.items.map((a) => <AppCard key={a.id} app={a} />)}
        </ul>
      )}
    </section>
  );
}
