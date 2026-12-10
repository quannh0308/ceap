import { useMutation, useQuery } from '@tanstack/react-query';
import { Link, useParams } from 'react-router-dom';
import { useApi, useAppConfig } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';

type Preview = components['schemas']['Preview'];

export const DISABLED_NOTES: Record<string, string> = {
  channel_not_connected: 'the action executor is not connected or its test call failed; connect it on the Actions page',
};

function CountList({ label, counts }: { label: string; counts: Record<string, number> }) {
  return (
    <dl aria-label={label}>
      {Object.entries(counts).map(([key, n]) => (
        <div key={key}>
          <dt>{key}</dt>
          <dd>{n}</dd>
        </div>
      ))}
    </dl>
  );
}

export function PreviewTotals({ preview }: { preview: Preview }) {
  const warnings = Object.entries(preview.notes).filter(([note]) => note in DISABLED_NOTES);
  return (
    <div>
      {warnings.map(([note, n]) => (
        <p key={note} role="alert" className="warning">
          Disabled executor: {DISABLED_NOTES[note]} ({n} gaps)
        </p>
      ))}
      <p>
        {preview.gapsFound} gaps in {preview.datasetRows} rows; {preview.eligibleGaps} eligible for {preview.eligibleSubjects} subjects.
      </p>
      <h2>Not eligible</h2>
      <CountList label="Not eligible" counts={preview.notEligible} />
      <h2>Chosen action per kind</h2>
      <CountList label="Chosen action" counts={preview.proposed} />
      <p>Holdout: about {preview.holdoutEstimate} subjects</p>
      <h2>Budget use</h2>
      <ul>
        {preview.budget.map((b) => (
          <li key={b.key}>
            {b.key}: {b.proposed} proposed, cap {b.cap}, {b.daysNeeded} days needed
          </li>
        ))}
      </ul>
      <p>Estimated cost: ${preview.cost.usd.toFixed(2)}</p>
    </div>
  );
}

function RunStatus({ runId }: { runId: string }) {
  const api = useApi();
  const pollMs = useAppConfig().pollMs ?? 5000;
  const run = useQuery({
    queryKey: ['run', runId],
    queryFn: async () => readData(await api.GET('/runs/{id}', { params: { path: { id: runId } } })),
    refetchInterval: (q) => (q.state.data?.status === 'running' || !q.state.data ? pollMs : false),
  });
  const r = run.data;
  return (
    <section>
      <p role="status">Preview {runId}: {r?.status ?? 'starting'}</p>
      {r?.error && <p role="alert">{r.error.message}</p>}
      {r?.preview && <PreviewTotals preview={r.preview} />}
    </section>
  );
}

export function PreviewPage() {
  const { id = '' } = useParams();
  const api = useApi();
  const start = useMutation({
    mutationFn: async () => readData(await api.POST('/programs/{id}/preview', { params: { path: { id } }, body: {} })),
  });
  return (
    <section>
      <h1>Stage 5: Preview {id}</h1>
      <button onClick={() => start.mutate()} disabled={start.isPending}>Preview</button>
      <Link to={`/programs/${id}/actions`}>Connect actions</Link>
      {start.isError && <p role="alert">{start.error.message}</p>}
      {start.data && <RunStatus runId={start.data.runId} />}
    </section>
  );
}
