import type { ReactNode } from 'react';
import { Link, NavLink } from 'react-router-dom';
import { Icon, type IconName } from './Icon';

const DESTINATIONS: [string, string, IconName][] = [
  ['/', 'Home', 'home'],
  ['/data', 'Data', 'data'],
  ['/programs', 'Programs', 'programs'],
  ['/apps', 'Apps', 'apps'],
];

interface AppShellProps {
  demo?: boolean;
  account?: ReactNode;
  children: ReactNode;
}

export function AppShell({ demo, account, children }: AppShellProps) {
  return (
    <div className="shell">
      <header className="top-bar">
        <Link to="/" className="brand">CEAP</Link>
        {demo && <span className="demo-chip" role="status">Demo data</span>}
        <NavLink to="/settings" className="icon-btn" aria-label="Settings" title="Settings">
          <Icon name="settings" />
        </NavLink>
        {account}
      </header>
      <nav aria-label="Main" className="nav-rail">
        {DESTINATIONS.map(([to, label, icon]) => (
          <NavLink key={to} to={to} end={to === '/'} className="nav-item">
            <span className="nav-indicator"><Icon name={icon} /></span>
            <span>{label}</span>
          </NavLink>
        ))}
      </nav>
      <main className="main">{children}</main>
    </div>
  );
}
