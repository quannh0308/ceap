import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData, withLists } from '../../api/result';
import type { components } from '../../api/schema';
import { Button } from '../../ui/Button';
import { Chip, type Tone } from '../../ui/Chip';
import { Dialog } from '../../ui/Dialog';
import { Skeleton } from '../../ui/Surfaces';
import { EnrichmentProposals } from './EnrichmentProposals';
import { NotReady } from './NotReady';
import { ASKING_POLL_MS } from './briefQueries';
import { plainWords } from '../../lib/plainWords';
import { readView, ViewToggle } from '../work/Flows';
import { rankLine } from '../../lib/rankWhy';
import { useUnderstood } from './homeQueries';

export type FamilyQuestions = components['schemas']['FamilyQuestions'];
export type AskedQuestion = components['schemas']['AskedQuestion'];

export const METHOD_WORDS: Record<string, string> = {
  aggregate: 'Aggregate',
  natural_experiment: 'Natural experiment',
  model: 'Model',
  holdout_test: 'Holdout test',
};

export const READINESS_WORDS: Record<string, string> = {
  ready: 'Ready',
  needs_enrichment: 'Needs enrichment',
  needs_test: 'Needs a test',
  cannot_answer: 'Cannot answer',
};

export const STRENGTH_WORDS: Record<string, string> = {
  observed: 'Observed',
  estimated_from_change: 'Estimated from a change',
  proven_by_test: 'Proven by test',
};

const READINESS_TONE: Record<string, Tone> = { ready: 'success', needs_test: 'warning', needs_enrichment: 'warning', cannot_answer: 'error' };

export function readAsked(data: FamilyQuestions): FamilyQuestions {
  return withLists(data, ['roles', 'goals', 'asked', 'cannot', 'enrichments', 'checks']);
}

export function useAsked(id: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['asked', id],
    queryFn: async () => readAsked(readData(await api.GET('/datasets/{id}/asked', { params: { path: { id } } }))),
    staleTime: 5 * 60 * 1000,
    retry: false,
    refetchInterval: (query) => (query.state.data?.status === 'asking' ? ASKING_POLL_MS : false),
  });
}

function usePickRole(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (role: string) => readAsked(readData(await api.PUT('/datasets/{id}/role', { params: { path: { id } }, body: { role } }))),
    onSuccess: (data) => client.setQueryData(['asked', id], data),
  });
}

/** describeCost writes a question's Athena cost; under a hundredth of a cent reads as under 0.0001 USD. */
export function describeCost(usd: number): string {
  if (usd < 0.0001) return 'under 0.0001 USD';
  return `${usd.toFixed(4)} USD`;
}

function storedRole(data: FamilyQuestions): string {
  return data.role ?? data.roles[0]?.id ?? '';
}

function describeRolePick(data: FamilyQuestions, asking: boolean): string {
  const who = data.rolePick === 'picked' ? 'Someone picked this role.' : 'CEAP uses the first role until someone picks one.';
  return `${who} Goal: ${data.goals.join('; ')}.${asking ? ' Asking again for the new role.' : ''}`;
}

/** RolePicker keeps a new role local until the owner saves it and confirms, because the saved role changes the questions for everyone. */
function RolePicker({ id, data }: { id: string; data: FamilyQuestions }) {
  const pick = usePickRole(id);
  const [choice, setChoice] = useState(storedRole(data));
  const [asking, setAsking] = useState(false);
  const name = data.roles.find((r) => r.id === choice)?.name ?? choice;
  const save = () => pick.mutate(choice, { onSettled: () => setAsking(false) });
  return (
    <fieldset className="role-picker">
      <legend>Your role</legend>
      <div className="role-picker-row">
        <label>
          <span className="visually-hidden">Role</span>
          <select value={choice} onChange={(e) => setChoice(e.target.value)}>
            {data.roles.map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}
          </select>
        </label>
        <Button variant="tonal" onClick={() => setAsking(true)} disabled={choice === data.role || pick.isPending}>Save</Button>
      </div>
      <p className="muted">{describeRolePick(data, pick.isPending)}</p>
      <Dialog title="Change the role?" open={asking} confirmLabel={`Save ${name}`} onConfirm={save} onClose={() => setAsking(false)} busy={pick.isPending}>
        <p>CEAP asks its questions again for {name}. Everyone who opens this data sees the questions for the new role.</p>
      </Dialog>
    </fieldset>
  );
}

function AnswerDetails({ q }: { q: AskedQuestion }) {
  const limits = q.limits ?? [];
  return (
    <>
      {q.band && <p className="muted">Noise band before the change: {q.band.lowPct}% to {q.band.highPct}% over {q.band.months} months.</p>}
      {q.test && <p className="muted">Test: {q.test.unit}; {q.test.size}; {q.test.duration}. {q.test.who}.</p>}
      {limits.length > 0 && (
        <details className="story-sql"><summary>What could also explain it</summary><ul>{limits.map((l) => <li key={l}>{l}</li>)}</ul></details>
      )}
    </>
  );
}

/** SqlDetails lists the cube queries behind an answer; a model answer reads its numbers from the model card instead. */
function SqlDetails({ q }: { q: AskedQuestion }) {
  if (q.sql.length === 0) {
    const from = q.method === 'model' ? 'the model card of its last judged run' : 'no query yet: the question waits for its source';
    return <p className="muted">Numbers from {from}.</p>;
  }
  return (
    <details className="story-sql">
      <summary>SQL</summary>
      {q.sql.map((s) => <pre key={s}><code>{s}</code></pre>)}
    </details>
  );
}

/** rankWhy says in one sentence why a question ranks where it does: what it covers and who can act on it. The score
 * maths behind it shows only in Engineer view. */
export function rankWhy(q: AskedQuestion): string {
  const cover = (q.why[0] ?? '').replace(/^value [\d.]+:\s*/, '');
  const act = (q.why[2] ?? '').replace(/^actionability [\d.]+:\s*/, '');
  return rankLine(q.rank, [cover && `it ${cover}`, act]);
}

function RankWhy({ q, engineer }: { q: AskedQuestion; engineer: boolean }) {
  if (!engineer) return <p className="muted rank-why">{plainWords(rankWhy(q))}</p>;
  return (
    <details className="story-sql">
      <summary>Why rank {q.rank}: score {q.score.toFixed(4)}</summary>
      <ul>{q.why.map((w) => <li key={w}>{w}</li>)}</ul>
      <p className="muted">Metric: {q.metric}, {q.formula}. Columns: {q.columns.join(', ')}.</p>
    </details>
  );
}

function QuestionCard({ q, engineer }: { q: AskedQuestion; engineer: boolean }) {
  return (
    <li className="asked-card">
      <div className="asked-head">
        <span className="asked-rank">{q.rank}</span>
        <strong className="asked-text">{plainWords(q.text)}</strong>
      </div>
      <div className="chip-row" aria-label="How CEAP answers it">
        <Chip title="Method">{METHOD_WORDS[q.method] ?? q.method}</Chip>
        <Chip tone={READINESS_TONE[q.readiness] ?? 'neutral'} title="Readiness">{READINESS_WORDS[q.readiness] ?? q.readiness}</Chip>
        <Chip tone="primary" title="Strength of the answer">{STRENGTH_WORDS[q.strength] ?? q.strength}</Chip>
        <span className="muted">Cost {describeCost(q.costUsd)}</span>
      </div>
      <p className="asked-answer">{plainWords(q.answer)}</p>
      <AnswerDetails q={q} />
      <RankWhy q={q} engineer={engineer} />
      <SqlDetails q={q} />
    </li>
  );
}

/** AskedQuestions lists the questions the question engine asked for the owner's role, ranked, each with its method,
 * readiness, cost, strength, answer and SQL, then what the data cannot answer. */
function notReady(data: FamilyQuestions, fallback?: ReactNode): ReactNode {
  if (data.status === 'asking') return <p role="status" className="muted">{data.reason}</p>;
  return fallback ?? <NotReady what="The questions" reason={data.reason} />;
}

/** useEngineerView is the view the owner picked, which shows on this page too, so the score maths never shows without
 * the control that hides it. */
function useEngineerView(id: string): { allowed: boolean; engineer: boolean; view: 'customer' | 'engineer'; setView: (v: 'customer' | 'engineer') => void } {
  const allowed = useUnderstood(id).data?.engineer ?? false;
  const [view, setView] = useState(readView());
  return { allowed, engineer: allowed && view === 'engineer', view, setView };
}

export function AskedQuestions({ id, fallback }: { id: string; fallback?: ReactNode }) {
  const asked = useAsked(id);
  const { allowed, engineer, view, setView } = useEngineerView(id);
  if (asked.isPending) return <Skeleton label="Loading the questions" />;
  if (asked.isError) return <NotReady what="The questions" error={asked.error} onRetry={() => void asked.refetch()} />;
  const data = asked.data;
  if (data.status !== 'ready') return <>{notReady(data, fallback)}</>;
  return (
    <div className="asked">
      <RolePicker id={id} data={data} />
      {allowed && <ViewToggle view={view} onChange={setView} />}
      <ol className="asked-list" aria-label="Questions CEAP asked">
        {data.asked.map((q) => <QuestionCard key={q.id} q={q} engineer={engineer} />)}
      </ol>
      <EnrichmentProposals id={id} data={data} />
      {data.cannot.length > 0 && (
        <section aria-label="What this data cannot answer">
          <h3 className="action-group-title">What this data cannot answer</h3>
          <ul>{data.cannot.map((c) => <li key={c}>{c}</li>)}</ul>
        </section>
      )}
      <p className="muted">
        {data.asked.length} questions from {data.queries} cube queries, {describeCost(data.costUsd ?? 0)} in all.
        {data.modelUsed ? ' The language model worded some of them from the aggregates only; each passed the number and cause checks.' : ' The words come from the templates.'}
      </p>
    </div>
  );
}
