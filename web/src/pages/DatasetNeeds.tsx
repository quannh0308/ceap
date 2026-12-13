import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { count } from '../lib/format';
import { Button } from '../ui/Button';
import { Chip } from '../ui/Chip';
import { useSnackbar } from '../ui/Snackbar';
import { Banner, Card, ErrorState, Skeleton } from '../ui/Surfaces';
import { APPROVERS_ONLY, useCanReview } from './DatasetChecks';

export type DataNeed = components['schemas']['DataNeed'];

const SOURCE_NAMES: Record<string, string> = { template: 'Required by a template', measured: 'Measured', proposed: 'Proposed by the language model' };
const REQUEST_NAMES: Record<string, string> = { open: 'Asked, waiting for the owner', accepted: 'The owner accepted', delivered: 'Delivered', declined: 'The owner declined' };

export function describeReach(n: DataNeed): string {
  const unlocks = n.unlocks.length > 0 ? ` and unlocks ${n.unlocks.join(', ')}` : '';
  return `Reaches ${count(n.reach.rows)} rows${unlocks}.`;
}

function useNeeds(id: string) {
  const api = useApi();
  return useQuery({ queryKey: ['needs', id], queryFn: async () => readData(await api.GET('/datasets/{id}/needs', { params: { path: { id } } })) });
}

function useNeedWrite(id: string) {
  const api = useApi();
  const queries = useQueryClient();
  const snack = useSnackbar();
  return useMutation({
    mutationFn: async ({ needId, action }: { needId: string; action: 'accept' | 'reject' | 'ask' }) => action === 'ask'
      ? readData(await api.POST('/datasets/{id}/needs/{needId}/request', { params: { path: { id, needId } }, body: {} }))
      : readData(await api.PUT('/datasets/{id}/needs/{needId}', { params: { path: { id, needId } }, body: { action } })),
    onSuccess: (n) => {
      snack(n.request ? 'Request recorded. Copy the text and send it to the data owner.' : `Need ${n.status === 'rejected' ? 'rejected' : 'accepted'}.`);
      void queries.invalidateQueries({ queryKey: ['needs', id] });
      void queries.invalidateQueries({ queryKey: ['insights', id] });
    },
  });
}

function NeedActions({ need, datasetId, canWrite }: { need: DataNeed; datasetId: string; canWrite: boolean }) {
  const write = useNeedWrite(datasetId);
  const [shown, setShown] = useState(false);
  const off = !canWrite || write.isPending;
  const send = (action: 'accept' | 'reject' | 'ask') => write.mutate({ needId: need.needId, action });
  const copy = () => { setShown(true); void navigator.clipboard?.writeText(`${need.requestText ?? ''}`.replace('Dataset page: /', `Dataset page: ${window.location.origin}/`)); };
  return (
    <>
      <div className="chip-row">
        {need.status === 'proposed' ? (
          <>
            <Button icon="check" disabled={off} onClick={() => send('accept')}>Accept</Button>
            <Button variant="text" icon="close" disabled={off} onClick={() => send('reject')}>Reject</Button>
          </>
        ) : (
          <Button icon="person" disabled={off || need.request != null} onClick={() => send('ask')}>Ask the owner for this data</Button>
        )}
        {need.requestText && <Button variant="outlined" icon="copy" onClick={copy}>Copy request</Button>}
      </div>
      {shown && <pre className="check-rule" aria-label={`Request for ${need.what}`}>{need.requestText}</pre>}
      {write.isError && <Banner tone="error" icon="error">{write.error.message}</Banner>}
    </>
  );
}

function DeliveredRow({ need }: { need: DataNeed }) {
  return (
    <li className="health-row">
      <p className="health-sentence"><strong>Delivered: {need.what}.</strong> {need.why} {need.effect.text}</p>
      {need.unlocks.length > 0 && <div className="chip-row">{need.unlocks.map((u) => <Chip key={u}>{u}</Chip>)}</div>}
      <Link className="text-link" to="/programs/new">Set it up</Link>
    </li>
  );
}

function NeedRow({ need, datasetId, canWrite }: { need: DataNeed; datasetId: string; canWrite: boolean }) {
  if (need.status === 'delivered') return <DeliveredRow need={need} />;
  return (
    <li className="health-row">
      <p className="health-sentence"><strong>{need.what}.</strong> {need.why}</p>
      <div className="chip-row">
        <Chip>{SOURCE_NAMES[need.source] ?? need.source}</Chip>
        {need.suggested && <Chip>Suggested column: {need.suggested.column} ({need.suggested.type}{need.suggested.personal ? ', personal data' : ''})</Chip>}
        {need.request && <Chip>{REQUEST_NAMES[need.request.status] ?? need.request.status}</Chip>}
      </div>
      <p className="muted">{describeReach(need)} {need.effect.measured ? 'Measured: ' : ''}{need.effect.text}</p>
      <NeedActions need={need} datasetId={datasetId} canWrite={canWrite} />
    </li>
  );
}

export function DatasetNeeds({ id }: { id: string }) {
  const needs = useNeeds(id);
  const canWrite = useCanReview();
  if (needs.isPending) return <Skeleton label="Loading what the data is missing" />;
  if (needs.isError) return <ErrorState error={needs.error} onRetry={() => void needs.refetch()} />;
  const list = needs.data.needs.filter((n) => n.status !== 'rejected');
  return (
    <Card title="What your data is missing">
      <p className="muted">Data health shows what is wrong with the columns you have. This list shows data you do not have yet, why it matters and what it would unlock, most rows reached first. Ask the owner of the data to add it; CEAP closes the need when a new version brings the column.</p>
      {!canWrite && <Banner tone="info" icon="person">{APPROVERS_ONLY}</Banner>}
      {list.length === 0 ? <p className="muted">Nothing is missing for the templates in the catalog.</p> : (
        <ul className="plain-list health-list" aria-label="Missing data">{list.map((n) => <NeedRow key={n.needId} need={n} datasetId={id} canWrite={canWrite} />)}</ul>
      )}
    </Card>
  );
}
