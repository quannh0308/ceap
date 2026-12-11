import { useMutation, useQuery } from '@tanstack/react-query';
import { Link, useParams } from 'react-router-dom';
import { useApi, useAppConfig } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { StatTiles } from '../components/StatTiles';
import { formatCount, formatUsd } from '../lib/format';

type Preview = components['schemas']['Preview'];

export const DISABLED_NOTES: Record<string, string> = {
  channel_not_connected: 'the action executor is not connected or its test call failed; connect it on the Actions page',
};

function CountList({ label, counts }: { label: string; counts: Record<string, number> }) {
  return (
    <dl aria-label={label} className="count-tiles">
      {Object.entries(counts).map(([key, n]) => (
        <div key={key}>
          <dt>{key}</dt>
          <dd>{formatCount(n)}</dd>
        </div>
      ))}
    </dl>
  );
}

function KeyNumbers({ preview }: { preview: Preview }) {
  const stats = [
    { label: 'Gaps found', value: formatCount(preview.gapsFound), detail: `in ${formatCount(preview.datasetRows)} rows`, caption: 'Rows that miss the goal.' },
    { label: 'Eligible gaps', value: formatCount(preview.eligibleGaps), detail: `${formatCount(preview.eligibleSubjects)} subjects`, caption: 'Gaps left after the exclusions.' },
    { label: 'Holdout', value: formatCount(preview.holdoutEstimate), detail: 'subjects, no action', caption: 'Gaps left alone on purpose to measure the effect.' },
    { label: 'Cost', value: formatUsd(preview.cost.usd), detail: 'estimated', caption: 'Estimated AWS cost of the run.' },
  ];
  return <StatTiles label="Key numbers" stats={stats} />;
}

export function PreviewTotals({ preview }: { preview: Preview }) {
  const warnings = Object.entries(preview.notes).filter(([note]) => note in DISABLED_NOTES);
  return (
    <div className="card">
      {warnings.map(([note, n]) => (
        <p key={note} role="alert" className="warning">
          Disabled executor: {DISABLED_NOTES[note]} ({n} gaps)
        </p>
      ))}
      <KeyNumbers preview={preview} />
      <p className="muted">
        {preview.gapsFound} gaps in {preview.datasetRows} rows; {preview.eligibleGaps} eligible for {preview.eligibleSubjects} subjects.
      </p>
      <h2>Not eligible</h2>
      <CountList label="Not eligible" counts={preview.notEligible} />
      <h2>Chosen action per kind</h2>
      <CountList label="Chosen action" counts={preview.proposed} />
      <p>Holdout: about {preview.holdoutEstimate} subjects</p>
      <h2>Budget use</h2>
      <ul className="plain-list">
        {preview.budget.map((b) => (
          <li key={b.key}>
            {b.key}: {b.proposed} proposed, cap {b.cap}, {b.daysNeeded} days needed
          </li>
        ))}
      </ul>
      <p>Estimated cost: ${preview.cost.usd.toFixed(2)}</p>
      <SampleGaps sample={preview.sample} />
    </div>
  );
}

function SampleGaps({ sample }: { sample: Preview['sample'] }) {
  if (sample.length === 0) return <p className="muted">The preview has no sample gaps.</p>;
  return (
    <div className="table-scroll">
      <table>
        <caption>Sample gaps</caption>
        <thead>
          <tr><th>Subject</th><th>Field</th><th>Chosen action</th></tr>
        </thead>
        <tbody>
          {sample.map((g) => (
            <tr key={g.gapId}>
              <td>{g.subject}</td>
              <td>{g.field}</td>
              <td>{g.eligible ? (g.proposed ?? 'none') : 'not eligible'}</td>
            </tr>
          ))}
        </tbody>
      </table>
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
      <p role="status" className="card">Preview {runId}: {r?.status ?? 'starting'}</p>
      {r?.error && <p role="alert">{r.error.message}</p>}
      {r?.preview && <PreviewTotals preview={r.preview} />}
    </section>
  );
}

type RunSummary = { runId: string; mode: string; status: string; startedAt: string };

export function pickLatestPreview(items: RunSummary[]): string | null {
  const dry = items.filter((r) => r.mode === 'dry_run').sort((a, b) => b.startedAt.localeCompare(a.startedAt));
  return dry[0]?.runId ?? null;
}

function LatestPreview({ programId }: { programId: string }) {
  const api = useApi();
  const runs = useQuery({
    queryKey: ['program-runs', programId],
    queryFn: async () => readData(await api.GET('/programs/{id}/runs', { params: { path: { id: programId } } })),
  });
  const runId = runs.data ? pickLatestPreview(runs.data.items as RunSummary[]) : null;
  if (runs.isPending) return <p className="loading">Loading the last preview…</p>;
  if (!runId) return <p className="muted">No preview yet. Press Preview to run the first one.</p>;
  return <RunStatus runId={runId} />;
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
      <p className="help">
        A preview is a dry run that changes nothing. It runs the program's gap query on the dataset, drops the rows the exclusions rule out, picks an action for each gap and counts what a live run would do.
      </p>
      <div className="toolbar">
        <button onClick={() => start.mutate()} disabled={start.isPending}>Preview</button>
        <Link className="button secondary" to={`/programs/${id}/actions`}>Connect actions</Link>
      </div>
      {start.isError && <p role="alert">{start.error.message}</p>}
      {start.data ? <RunStatus runId={start.data.runId} /> : <LatestPreview programId={id} />}
    </section>
  );
}
