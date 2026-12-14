import type { ReactNode } from 'react';
import { EmptyState } from '../../ui/Surfaces';

export function NotReady({ what, reason, action }: { what: string; reason?: string; action?: ReactNode }) {
  return <EmptyState icon="schedule" title={`${what} is not ready yet`} text={reason ?? 'CEAP has not built this page for this data yet. Check back soon.'} action={action} />;
}

export function describeState(state: string, reason?: string): string | undefined {
  if (state === 'building') return reason ?? 'CEAP is building it now. This takes a few minutes.';
  if (state === 'unavailable') return reason ?? 'This data does not have what this page needs.';
  return undefined;
}
