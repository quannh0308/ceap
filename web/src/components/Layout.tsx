import { NavLink, Outlet } from 'react-router-dom';
import { useAppConfig } from '../api/context';
import { useSession } from '../auth/session';

const LINKS: [string, string][] = [
  ['/', 'Deploy'],
  ['/datasets', 'Data'],
  ['/programs', 'Programs'],
  ['/tokens', 'Agent tokens'],
];

export function Layout() {
  const config = useAppConfig();
  const { idToken, signOut } = useSession();
  return (
    <div>
      {config.demo && (
        <p role="status" className="demo-banner">
          Demo data
        </p>
      )}
      <nav aria-label="Stages">
        {LINKS.map(([to, label]) => (
          <NavLink key={to} to={to} end={to === '/'}>
            {label}
          </NavLink>
        ))}
        {idToken && !config.demo && <button onClick={signOut}>Sign out</button>}
      </nav>
      <main>
        <Outlet />
      </main>
    </div>
  );
}
