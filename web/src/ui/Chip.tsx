import type { ReactNode } from 'react';
import { label } from '../lib/words';

export type Tone = 'neutral' | 'primary' | 'success' | 'warning' | 'error';

const TONES: Record<string, Tone> = {
  succeeded: 'success',
  READY: 'success',
  CONFIRMED: 'success',
  ok: 'success',
  executed: 'success',
  live: 'primary',
  running: 'primary',
  awaiting_approval: 'warning',
  partially_succeeded: 'warning',
  PROPOSED: 'warning',
  NEEDS_INPUT: 'warning',
  insufficient_data: 'warning',
  deferred: 'warning',
  failed: 'error',
  FAILED: 'error',
  rejected: 'error',
};

export function toneOf(status: string): Tone {
  return TONES[status] ?? 'neutral';
}

export function Chip({ tone = 'neutral', children, selected, onClick, title }: { tone?: Tone; children: ReactNode; selected?: boolean; onClick?: () => void; title?: string }) {
  if (onClick) {
    return (
      <button type="button" className={`chip chip-filter chip-${tone}`} aria-pressed={selected ?? false} onClick={onClick}>
        {children}
      </button>
    );
  }
  return <span className={`chip chip-${tone}`} title={title}>{children}</span>;
}

export function StatusChip({ status }: { status: string }) {
  return <Chip tone={toneOf(status)}>{label(status)}</Chip>;
}
