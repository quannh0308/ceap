import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { useParams } from 'react-router-dom';
import { useDataset } from '../../api/queries';
import { ApiError } from '../../api/result';
import { Button, LinkButton } from '../../ui/Button';
import { EmptyState } from '../../ui/Surfaces';

export const CONFIRM_FIRST = 'Confirm what each column means first';

interface NotReadyProps {
  what: string;
  reason?: string;
  action?: ReactNode;
  titled?: boolean;
  failed?: boolean;
  error?: unknown;
  onRetry?: () => void;
}

export const COULD_NOT_LOAD = 'CEAP could not read this page just now. Nothing is lost; try again in a moment.';

export function isLoadFailure(error: unknown): boolean {
  if (error instanceof ApiError) return error.status >= 500;
  return error instanceof Error;
}

function useUnconfirmed(id: string, failed: boolean): boolean {
  const status = useDataset(id).data?.schema.status;
  return failed && id !== '' && status !== undefined && status !== 'CONFIRMED';
}

function useHeading(titled: boolean) {
  const ref = useRef<HTMLDivElement>(null);
  const [other, setOther] = useState(false);
  useLayoutEffect(() => {
    const page = ref.current?.closest('.data-home-main') ?? document.body;
    setOther([...page.querySelectorAll('h1')].some((h) => !ref.current?.contains(h)));
  }, []);
  return { ref, heading: titled || other ? 'h2' as const : 'h1' as const };
}

export function NotReady({ what, reason, action, titled = false, failed = reason === undefined, error, onRetry }: NotReadyProps) {
  const { id = '' } = useParams();
  const { ref, heading } = useHeading(titled);
  const unconfirmed = useUnconfirmed(id, failed);
  const broke = isLoadFailure(error);
  return (
    <div ref={ref}>
      {broke
        ? <EmptyState heading={heading} icon="error" title={`${what} could not load`} text={COULD_NOT_LOAD} action={onRetry && <Button variant="outlined" onClick={onRetry}>Try again</Button>} />
        : unconfirmed
        ? <EmptyState heading={heading} icon="info" title="CEAP has not read this data yet" text={`CEAP reads the data only after you confirm what each column means, then builds ${what.charAt(0).toLowerCase()}${what.slice(1)}.`} action={<LinkButton to={`/data/${id}/details/columns`}>{CONFIRM_FIRST}</LinkButton>} />
        : <EmptyState heading={heading} icon="schedule" title={`${what} is not ready yet`} text={reason ?? 'CEAP has not built this page for this data yet. Check back soon.'} action={action} />}
    </div>
  );
}

export function describeState(state: string, reason?: string): string | undefined {
  if (state === 'building') return reason ?? 'CEAP is building it now. This takes a few minutes.';
  if (state === 'unavailable') return reason ?? 'This data does not have what this page needs.';
  return undefined;
}
