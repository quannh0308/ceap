import { useQuery } from '@tanstack/react-query';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { percent } from '../lib/format';
import { Chip } from '../ui/Chip';
import { DataTable, type Column } from '../ui/DataTable';
import { Card, ErrorState, Skeleton } from '../ui/Surfaces';

type Candidate = components['schemas']['Candidate'];
type Drift = components['schemas']['Drift'];
type FeatureDrift = Drift['features'][number];

const STATUS_WORDS: Record<Candidate['status'], string> = {
  scored: 'Scored, needs more rows to judge',
  offline_passed: 'Beat the champion on the test set, ready for a live check',
  offline_failed: 'Did not beat the champion on the test set',
  live: 'In a live check against the champion',
  champion: 'Champion: in use today',
  rejected: 'Rejected',
  retired: 'Retired',
};

export function describeCandidate(c: Candidate): string {
  const card = c.scorecard;
  const [low, high] = card.ci95;
  const range = low === undefined || high === undefined || card.rows === 0 ? '' : ` (95% range ${percent(low)} to ${percent(high)})`;
  const cost = card.costPerAction > 0 ? `, $${card.costPerAction.toFixed(5)} per action` : ', no model cost';
  return `${percent(card.value)} right on ${card.rows} test rows${range}${cost}.`;
}

function useCandidates(programId: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['candidates', programId],
    queryFn: async () => readData(await api.GET('/programs/{id}/candidates', { params: { path: { id: programId } } })),
  });
}

function CandidateRow({ c }: { c: Candidate }) {
  return (
    <li>
      <strong>{c.id}</strong> <span className="muted">({c.kind.replace('_', ' ')})</span>
      <div>{STATUS_WORDS[c.status]}. {describeCandidate(c)}</div>
      <div className="muted">{c.reason}. Test set {c.evalSet}.</div>
    </li>
  );
}

const DRIFT_COLUMNS: Column<FeatureDrift>[] = [
  { key: 'feature', header: 'Model input', render: (f) => f.feature.replace(/_/g, ' ') },
  { key: 'psi', header: 'Drift (PSI)', render: (f) => f.psi.toFixed(3) },
  { key: 'status', header: 'Status', render: (f) => (f.drifted ? <Chip tone="warning">Drifted</Chip> : <Chip>Stable</Chip>) },
];

export function describeDrift(d: Drift): string {
  const moved = d.features.filter((f) => f.drifted).length;
  const verdict = moved === 0 ? 'No input has drifted.' : `${moved} of ${d.features.length} inputs drifted, so the model may score worse than it did in training.`;
  return `Checked on ${d.week}. ${verdict}`;
}

export function DriftCard({ drift }: { drift?: Drift }) {
  return (
    <Card title="Drift">
      <p>Each week CEAP compares every model input in the last 7 days with the training window. A population stability index (PSI)
        above {drift?.limit ?? 0.2} means the input now looks different, and an attention item is raised.</p>
      {drift ? (
        <>
          <p>{describeDrift(drift)}</p>
          <DataTable caption="Drift per model input" columns={DRIFT_COLUMNS} rows={drift.features} rowKey={(f) => f.feature} />
        </>
      ) : <p>No drift check yet. The first one runs on the Monday after the model is trained.</p>}
    </Card>
  );
}

export function CandidatesCard({ programId, hasModel = false }: { programId: string; hasModel?: boolean }) {
  const query = useCandidates(programId);
  if (query.isPending) return <Skeleton lines={3} />;
  if (query.isError) return <ErrorState error={query.error} onRetry={() => void query.refetch()} />;
  const items = query.data.candidates;
  return (
    <>
    <Card title="Candidates">
      <p>Every way this program can fill or rank is a candidate. Each one is scored on the same frozen test set of hidden values,
        and it replaces the champion only when its lower bound is above the champion's upper bound there, its cost per correct fill fits the daily spend cap, and it wins again live against the holdout.</p>
      {items.length === 0 ? <p>No candidates scored yet. A practice run scores each fill method on hidden values.</p>
        : <ul className="candidate-list">{items.map((c) => <CandidateRow key={`${c.kind}:${c.id}`} c={c} />)}</ul>}
    </Card>
    {(hasModel || query.data.drift) && <DriftCard drift={query.data.drift} />}
    </>
  );
}
