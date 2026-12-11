import { useQuery } from '@tanstack/react-query';
import { Link, NavLink, Outlet, useLocation } from 'react-router-dom';
import { useApi, useAppConfig } from '../api/context';
import { readData } from '../api/result';
import { useSession } from '../auth/session';
import { preferRealIds } from '../lib/testData';
import { buildStageLink, findStage, STAGES } from '../lib/stages';

const LINKS: [string, string][] = [
  ['/datasets', 'Data'],
  ['/programs', 'Programs'],
  ['/models', 'Models'],
  ['/apps', 'App Store'],
  ['/tokens', 'Agent tokens'],
];

function TopBar() {
  const config = useAppConfig();
  const { idToken, signOut } = useSession();
  return (
    <header className="topbar">
      <Link to="/" className="brand">CEAP</Link>
      {config.demo && (
        <p role="status" className="demo-banner">
          Demo data
        </p>
      )}
      <nav aria-label="Main" className="topnav">
        {LINKS.map(([to, label]) => (
          <NavLink key={to} to={to}>
            {label}
          </NavLink>
        ))}
      </nav>
      {idToken && !config.demo && <button className="secondary" onClick={signOut}>Sign out</button>}
    </header>
  );
}

function stepState(stage: number, current: number | null): string {
  if (current === null || stage > current) return 'todo';
  return stage === current ? 'current' : 'done';
}

function useNewestDataset(): string | undefined {
  const api = useApi();
  const { idToken } = useSession();
  const list = useQuery({ queryKey: ['datasets'], queryFn: async () => readData(await api.GET('/datasets')), enabled: idToken !== null });
  return preferRealIds((list.data?.items ?? []).map((d) => d.id)).at(-1);
}

function Stepper() {
  const path = useLocation().pathname;
  const current = findStage(path);
  const newest = useNewestDataset();
  return (
    <nav aria-label="Onboarding stages" className="sidebar">
      <ol className="stepper">
        {STAGES.map((name, i) => {
          const stage = i + 1;
          const state = stepState(stage, current);
          return (
            <li key={name}>
              <Link to={buildStageLink(stage, path, newest)} className={`step step-${state}`} aria-current={state === 'current' ? 'step' : undefined}>
                <span className="step-number" aria-hidden="true">{stage}</span>
                <span className="step-name">{name}</span>
              </Link>
            </li>
          );
        })}
      </ol>
    </nav>
  );
}

export function Layout() {
  const { restoring } = useSession();
  return (
    <div className="app">
      <TopBar />
      <div className="body">
        <Stepper />
        <main className="content">
          {restoring ? <p className="loading" role="status">Signing you in…</p> : <Outlet />}
        </main>
      </div>
    </div>
  );
}
