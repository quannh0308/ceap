import { useState, type ReactNode } from 'react';
import { Link, NavLink } from 'react-router-dom';
import { useUnit, withUnit } from '../lib/unit';
import { Icon, type IconName } from './Icon';
import { Logo } from './Logo';

export interface Place {
  to: string;
  label: string;
  icon: IconName;
  badge?: number;
  more?: boolean;
}

export const PLACES: Place[] = [
  { to: '/', label: 'Home', icon: 'home' },
  { to: '/data', label: 'Data', icon: 'data' },
  { to: '/models', label: 'Models', icon: 'models' },
  { to: '/programs', label: 'Programs', icon: 'programs' },
  { to: '/reports', label: 'Reports', icon: 'reports', more: true },
  { to: '/apps', label: 'Apps', icon: 'apps', more: true },
];

interface AppShellProps {
  demo?: boolean;
  account?: ReactNode;
  search?: ReactNode;
  unit?: ReactNode;
  badges?: Record<string, number>;
  children: ReactNode;
}

function PlaceLink({ place, badge, onClick }: { place: Place; badge?: number; onClick?: () => void }) {
  const unit = useUnit();
  return (
    <NavLink to={withUnit(place.to, unit)} end={place.to === '/'} className={place.more ? 'nav-item nav-extra' : 'nav-item'} onClick={onClick}>
      <span className="nav-indicator"><Icon name={place.icon} />{badge ? <span className="nav-badge" aria-hidden="true">{badge}</span> : null}</span>
      <span>{place.label}{badge ? <span className="visually-hidden">, {badge} need you</span> : null}</span>
    </NavLink>
  );
}

function MoreSheet({ badges, onClose }: { badges: Record<string, number>; onClose: () => void }) {
  const unit = useUnit();
  return (
    <div className="more-sheet" role="menu" aria-label="More places">
      {PLACES.filter((p) => p.more).map((p) => (
        <Link key={p.to} to={withUnit(p.to, unit)} role="menuitem" className="more-item" onClick={onClose}><Icon name={p.icon} /> {p.label}{badges[p.to] ? ` (${badges[p.to]})` : ''}</Link>
      ))}
      <Link to="/settings" role="menuitem" className="more-item" onClick={onClose}><Icon name="settings" /> Settings</Link>
    </div>
  );
}

export function AppShell({ demo, account, search, unit, badges = {}, children }: AppShellProps) {
  const [more, setMore] = useState(false);
  return (
    <div className="shell">
      <header className="top-bar">
        <Link to="/" className="brand" aria-label="CEAP"><Logo /><span className="brand-name">CEAP</span></Link>
        {unit}
        {search}
        {demo && <span className="demo-chip" role="status">Demo data</span>}
        <NavLink to="/settings" className="icon-btn" aria-label="Settings" title="Settings">
          <Icon name="settings" />
        </NavLink>
        {account}
      </header>
      <nav aria-label="Main" className="nav-rail">
        {PLACES.map((p) => <PlaceLink key={p.to} place={p} badge={badges[p.to]} />)}
        <button type="button" className="nav-item nav-more" aria-expanded={more} aria-haspopup="menu" onClick={() => setMore((m) => !m)}>
          <span className="nav-indicator"><Icon name="more" /></span>
          <span>More</span>
        </button>
        {more && <MoreSheet badges={badges} onClose={() => setMore(false)} />}
      </nav>
      <main className="main">{children}</main>
    </div>
  );
}
