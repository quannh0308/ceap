import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useApi } from '../api/context';
import type { ApiClient } from '../api/client';
import { describeError, readData } from '../api/result';
import { PreviewTotals } from './PreviewPage';

class ForbiddenError extends Error {}

async function decideRun(api: ApiClient, id: string, decision: 'approve' | 'reject') {
  const result = await api.POST('/runs/{id}/approve', { params: { path: { id } }, body: { decision } });
  if (result.response.status === 403) throw new ForbiddenError(describeError(result));
  return readData(result);
}

function Decision({ runId }: { runId: string }) {
  const api = useApi();
  const client = useQueryClient();
  const [forbidden, setForbidden] = useState<string | null>(null);
  const decide = useMutation({
    mutationFn: (decision: 'approve' | 'reject') => decideRun(api, runId, decision),
    onSuccess: () => client.invalidateQueries({ queryKey: ['run', runId] }),
    onError: (err) => err instanceof ForbiddenError && setForbidden(err.message),
  });
  const disabled = forbidden !== null || decide.isPending;
  return (
    <div className="toolbar">
      <button disabled={disabled} onClick={() => decide.mutate('approve')}>Approve</button>
      <button className="secondary" disabled={disabled} onClick={() => decide.mutate('reject')}>Reject</button>
      {forbidden && <p role="alert">You cannot approve this run: {forbidden}</p>}
      {decide.isError && !forbidden && <p role="alert">{decide.error.message}</p>}
      {decide.data && <p role="status">Run is now {decide.data.status}</p>}
    </div>
  );
}

export function RunPage() {
  const { id = '' } = useParams();
  const api = useApi();
  const run = useQuery({ queryKey: ['run', id], queryFn: async () => readData(await api.GET('/runs/{id}', { params: { path: { id } } })) });
  const r = run.data;
  return (
    <section>
      <h1>Stage 7: Approve run {id}</h1>
      {run.isError && <p role="alert">{run.error.message}</p>}
      {r && (
        <>
          <p className="card">
            {r.programId} version {r.programVersion}, {r.mode}: <strong className={`pill pill-${r.status}`}>{r.status}</strong>
          </p>
          {r.preview && <PreviewTotals preview={r.preview} />}
          {r.status === 'awaiting_approval' && <Decision runId={id} />}
          <Link className="button secondary" to={`/programs/${r.programId}/results`}>Results</Link>
        </>
      )}
    </section>
  );
}
