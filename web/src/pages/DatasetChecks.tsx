import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { plainWords, ruleWords } from '../lib/plainWords';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { isApprover } from '../auth/jwt';
import { useSession } from '../auth/session';
import { count, percent } from '../lib/format';
import { readableName } from '../lib/words';
import { Button } from '../ui/Button';
import { Chip } from '../ui/Chip';
import { useSnackbar } from '../ui/Snackbar';
import { Banner, Card, ErrorState, Fold, Skeleton } from '../ui/Surfaces';

export type DatasetCheck = components['schemas']['DatasetCheck'];
type Review = components['schemas']['CheckReview'];

export const APPROVERS_ONLY = 'Only approvers can review checks.';

const KIND_NAMES: Record<string, string> = { expected: 'Normal, not an error', rule: 'Rule every row meets' };

function shareWords(share: number): string {
  return share > 0 && share < 0.001 ? 'under 0.1%' : percent(share);
}

export function describeMatches(c: DatasetCheck): string {
  if (c.matches == null || !c.rows) return 'Not measured yet.';
  const share = c.matches / c.rows;
  const line = `Matches ${count(c.matches)} of ${count(c.rows)} rows (${shareWords(share)}).`;
  if (c.kind !== 'rule' || c.matches >= c.rows) return line;
  return `${line} The other ${count(c.rows - c.matches)} rows (${shareWords(1 - share)}) would break it.`;
}

export function kindName(c: DatasetCheck): string {
  if (c.kind === 'rule' && c.source === 'proposed') return 'Rule to test';
  return KIND_NAMES[c.kind] ?? c.kind;
}

export function useCanReview(): boolean {
  return isApprover(useSession().idToken);
}

function useChecks(id: string) {
  const api = useApi();
  return useQuery({ queryKey: ['checks', id], queryFn: async () => readData(await api.GET('/datasets/{id}/checks', { params: { path: { id } } })) });
}

function useReview(id: string) {
  const api = useApi();
  const queries = useQueryClient();
  const snack = useSnackbar();
  return useMutation({
    mutationFn: async ({ checkId, body }: { checkId: string; body: Review }) =>
      readData(await api.PUT('/datasets/{id}/checks/{checkId}', { params: { path: { id, checkId } }, body })),
    onSuccess: (c) => {
      snack(c.status === 'rejected' ? 'Check rejected.' : 'Check accepted. It runs with the next checks.');
      void queries.invalidateQueries({ queryKey: ['checks', id] });
      void queries.invalidateQueries({ queryKey: ['insights', id] });
    },
  });
}

function EditForm({ check, busy, onSave, onCancel }: { check: DatasetCheck; busy: boolean; onSave: (b: Review) => void; onCancel: () => void }) {
  const [rule, setRule] = useState(check.rule ?? '');
  const [explain, setExplain] = useState(check.explain);
  const [kind, setKind] = useState(check.kind === 'expected' ? 'expected' : 'rule');
  const submit = (e: FormEvent) => {
    e.preventDefault();
    onSave({ action: 'edit', rule, explain, kind: kind as 'rule' | 'expected' });
  };
  return (
    <form className="check-edit" onSubmit={submit} aria-label={`Edit ${check.explain}`}>
      <label className="field">Rule (one SQL condition)<textarea value={rule} maxLength={500} onChange={(e) => setRule(e.target.value)} /></label>
      <label className="field">Kind
        <select value={kind} onChange={(e) => setKind(e.target.value)}>
          <option value="rule">Rule every row meets</option>
          <option value="expected">Normal, not an error</option>
        </select>
      </label>
      <label className="field">In plain words<textarea value={explain} maxLength={400} onChange={(e) => setExplain(e.target.value)} /></label>
      <div className="chip-row">
        <Button type="submit" icon="check" disabled={busy || rule.trim() === ''}>Save and accept</Button>
        <Button variant="text" onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  );
}

function ReviewActions({ check, datasetId, canReview }: { check: DatasetCheck; datasetId: string; canReview: boolean }) {
  const review = useReview(datasetId);
  const [editing, setEditing] = useState(false);
  const send = (body: Review) => review.mutate({ checkId: check.checkId, body }, { onSuccess: () => setEditing(false) });
  const off = !canReview || review.isPending;
  return (
    <>
      {editing ? <EditForm check={check} busy={review.isPending} onSave={send} onCancel={() => setEditing(false)} /> : (
        <div className="chip-row">
          <Button icon="check" disabled={off} onClick={() => send({ action: 'accept' })}>Accept</Button>
          <Button variant="outlined" icon="edit" disabled={off} onClick={() => setEditing(true)}>Edit</Button>
          <Button variant="text" icon="close" disabled={off} onClick={() => send({ action: 'reject' })}>Reject</Button>
        </div>
      )}
      {review.isError && <Banner tone="error" icon="error">{review.error.message}</Banner>}
    </>
  );
}

function CheckRow({ check, datasetId, canReview }: { check: DatasetCheck; datasetId: string; canReview?: boolean }) {
  return (
    <li className="health-row">
      <p className="health-sentence">{plainWords(check.explain)}</p>
      <div className="chip-row">
        <Chip>{kindName(check)}</Chip>
        {check.column && <Chip title={check.column}>Column: {readableName(check.column)}</Chip>}
      </div>
      {check.source === 'proposed' && <p className="muted">{describeMatches(check)}</p>}
      {check.rule && <details className="check-rule"><summary>Show the rule</summary><p>{ruleWords(check.rule)}</p></details>}
      {canReview !== undefined && <ReviewActions check={check} datasetId={datasetId} canReview={canReview} />}
    </li>
  );
}

function CheckList({ label, checks, datasetId, canReview }: { label: string; checks: DatasetCheck[]; datasetId: string; canReview?: boolean }) {
  return <ul className="plain-list health-list" aria-label={label}>{checks.map((c) => <CheckRow key={c.checkId} check={c} datasetId={datasetId} canReview={canReview} />)}</ul>;
}

function ProposedCard({ checks, datasetId }: { checks: DatasetCheck[]; datasetId: string }) {
  const canReview = useCanReview();
  return (
    <Card title="Proposed checks, to review" id="checks-proposed">
      <p className="muted">CEAP's language model proposed these from the findings. Each was run on the data once: a rule that matched no row or every row was dropped. An accepted check runs with the built-in checks.</p>
      {!canReview && <Banner tone="info" icon="person">{APPROVERS_ONLY}</Banner>}
      {checks.length === 0 ? <p className="muted">Nothing to review.</p> : <CheckList label="Proposed checks" checks={checks} datasetId={datasetId} canReview={canReview} />}
    </Card>
  );
}

export function DatasetChecks({ id }: { id: string }) {
  const checks = useChecks(id);
  if (checks.isPending) return <Skeleton label="Loading checks" />;
  if (checks.isError) return <ErrorState error={checks.error} onRetry={() => void checks.refetch()} />;
  const { builtIn, proposed, accepted } = checks.data;
  return (
    <>
      <ProposedCard checks={proposed} datasetId={id} />
      {accepted.length === 0
        ? <p className="muted" id="checks-accepted">No accepted checks yet. Accept a proposed check, or mark a finding as normal.</p>
        : <Card title="Accepted checks" id="checks-accepted"><CheckList label="Accepted checks" checks={accepted} datasetId={id} /></Card>}
      <div id="checks-built-in">
        <Fold title={`Built-in checks (${builtIn.length})`}>
          <p className="muted">These run on every version and cannot be changed here.</p>
          <ul className="plain-list" aria-label="Built-in checks">{builtIn.map((c) => <li key={c.checkId}>{plainWords(c.explain)}</li>)}</ul>
        </Fold>
      </div>
    </>
  );
}

