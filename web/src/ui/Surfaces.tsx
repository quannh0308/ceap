import { useEffect, useState, type ReactNode } from 'react';
import { Button } from './Button';
import { Icon, type IconName } from './Icon';
import { ApiError, isNotFound } from '../api/result';

type CardVariant = 'elevated' | 'filled' | 'outlined';

interface CardProps {
  title?: ReactNode;
  label?: string;
  variant?: CardVariant;
  actions?: ReactNode;
  id?: string;
  children?: ReactNode;
}

export function Card({ title, label, variant = 'outlined', actions, id, children }: CardProps) {
  return (
    <section className={`card card-${variant}`} id={id} aria-label={label ?? (typeof title === 'string' ? title : undefined)}>
      {(title || actions) && (
        <header className="card-header">
          {title && <h2 className="card-title">{title}</h2>}
          {actions && <div className="card-actions">{actions}</div>}
        </header>
      )}
      {children}
    </section>
  );
}

export function Banner({ tone, icon, children, action }: { tone: 'success' | 'warning' | 'error' | 'info'; icon: IconName; children: ReactNode; action?: ReactNode }) {
  return (
    <div className={`banner banner-${tone}`} role={tone === 'error' ? 'alert' : 'status'}>
      <Icon name={icon} size={20} />
      <div className="banner-text">{children}</div>
      {action}
    </div>
  );
}

export const SLOW_MS = 5000;

function useSlow(): boolean {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setSlow(true), SLOW_MS);
    return () => clearTimeout(timer);
  }, []);
  return slow;
}

export function Skeleton({ lines = 3, label = 'Loading' }: { lines?: number; label?: string }) {
  const slow = useSlow();
  return (
    <div className="skeleton" role="status" aria-label={label}>
      {Array.from({ length: lines }, (_, i) => <span key={i} className="skeleton-line" />)}
      {slow && <span className="skeleton-slow">Still loading... CEAP may be counting a large table.</span>}
    </div>
  );
}

export function EmptyState({ icon = 'info', title, text, action, heading: Heading = 'h2' }: { icon?: IconName; title: string; text: string; action?: ReactNode; heading?: 'h1' | 'h2' }) {
  return (
    <div className="empty-state">
      <Icon name={icon} size={40} />
      <Heading className="empty-title">{title}</Heading>
      <p>{text}</p>
      {action}
    </div>
  );
}

export function describeProblem(error: unknown): string {
  const message = error instanceof Error ? error.message : String(error);
  if (/not_an_approver|approver/i.test(message)) return 'Only approvers can do this. Ask an approver.';
  if (/failed to fetch|network/i.test(message)) return 'CEAP could not be reached. Check your connection.';
  if (error instanceof ApiError && error.status >= 502 && error.status <= 504 && error.code !== 'llm_unavailable') return 'CEAP could not load this just now. Try again in a moment.';
  return message;
}

export const NOT_IN_REACH = 'Not found. CEAP has no such object, or it belongs to a unit outside your reach. If you expect to see it, ask an admin of that unit for a grant.';

export function ErrorState({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  if (isNotFound(error)) {
    return (
      <div className="error-state" role="alert">
        <Icon name="info" size={24} />
        <p>{NOT_IN_REACH}</p>
      </div>
    );
  }
  return (
    <div className="error-state" role="alert">
      <Icon name="error" size={24} />
      <p>Something went wrong: {describeProblem(error)}</p>
      {onRetry && <Button variant="outlined" onClick={onRetry}>Retry</Button>}
    </div>
  );
}

export function PageHeader({ title, subtitle, actions, children }: { title: ReactNode; subtitle?: ReactNode; actions?: ReactNode; children?: ReactNode }) {
  return (
    <header className="page-header">
      <div className="page-heading">
        <h1>{title}</h1>
        {subtitle && <p className="page-subtitle">{subtitle}</p>}
        {children}
      </div>
      {actions && <div className="page-actions">{actions}</div>}
    </header>
  );
}

export function Fold({ title, open = false, id, children }: { title: string; open?: boolean; id?: string; children: ReactNode }) {
  return (
    <details className="fold" open={open} id={id}>
      <summary className="fold-summary">{title}</summary>
      <div className="fold-body">{children}</div>
    </details>
  );
}
