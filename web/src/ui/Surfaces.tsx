import type { ReactNode } from 'react';
import { Button } from './Button';
import { Icon, type IconName } from './Icon';

type CardVariant = 'elevated' | 'filled' | 'outlined';

interface CardProps {
  title?: ReactNode;
  label?: string;
  variant?: CardVariant;
  actions?: ReactNode;
  children?: ReactNode;
}

export function Card({ title, label, variant = 'outlined', actions, children }: CardProps) {
  return (
    <section className={`card card-${variant}`} aria-label={label ?? (typeof title === 'string' ? title : undefined)}>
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

export function Skeleton({ lines = 3, label = 'Loading' }: { lines?: number; label?: string }) {
  return (
    <div className="skeleton" role="status" aria-label={label}>
      {Array.from({ length: lines }, (_, i) => <span key={i} className="skeleton-line" />)}
    </div>
  );
}

export function EmptyState({ icon = 'info', title, text, action }: { icon?: IconName; title: string; text: string; action?: ReactNode }) {
  return (
    <div className="empty-state">
      <Icon name={icon} size={40} />
      <h2 className="empty-title">{title}</h2>
      <p>{text}</p>
      {action}
    </div>
  );
}

export function describeProblem(error: unknown): string {
  const message = error instanceof Error ? error.message : String(error);
  if (/not_an_approver|approver/i.test(message)) return 'Only approvers can do this. Ask an approver.';
  if (/failed to fetch|network/i.test(message)) return 'CEAP could not be reached. Check your connection.';
  return message;
}

export function ErrorState({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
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
