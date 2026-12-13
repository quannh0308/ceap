import { useQuery } from '@tanstack/react-query';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { percent } from '../lib/format';
import { Card, ErrorState, Skeleton } from '../ui/Surfaces';

type Candidate = components['schemas']['Candidate'];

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

export function CandidatesCard({ programId }: { programId: string }) {
  const query = useCandidates(programId);
  if (query.isPending) return <Skeleton lines={3} />;
  if (query.isError) return <ErrorState error={query.error} onRetry={() => void query.refetch()} />;
  const items = query.data.candidates;
  return (
    <Card title="Candidates">
      <p>Every way this program can fill or rank is a candidate. Each one is scored on the same frozen test set of hidden values,
        and it replaces the champion only when it beats the champion's lower bound there and then again live against the holdout.</p>
      {items.length === 0 ? <p>No candidates scored yet. A practice run scores each fill method on hidden values.</p>
        : <ul className="candidate-list">{items.map((c) => <CandidateRow key={`${c.kind}:${c.id}`} c={c} />)}</ul>}
    </Card>
  );
}
