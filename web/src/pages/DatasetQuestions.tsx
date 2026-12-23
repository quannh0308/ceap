import { PinToReport } from './work/PinToReport';
import { SourceButton } from './work/SourcePanel';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from 'react-router-dom';
import { useApi } from '../api/context';
import { useDataset } from '../api/queries';
import { NotReady } from './data/NotReady';
import { type Draft, saveDraft } from '../lib/draft';
import { Button } from '../ui/Button';
import { count, percent } from '../lib/format';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import Chart from '../ui/Chart';
import { buildTopValuesOption } from '../ui/chartOptions';
import { useChartColors } from '../ui/chartTheme';
import { Chip } from '../ui/Chip';
import { Card, ErrorState, Skeleton } from '../ui/Surfaces';
import { plainWords, ruleWords } from '../lib/plainWords';
import { lowerFirst } from './data/Understood';

export type DataQuestion = components['schemas']['DataQuestion'];

const KIND_NAMES: Record<string, string> = {
  concentration: 'Concentration',
  skew: 'Few hold most',
  repeat: 'Repeats',
  contradiction: 'Contradiction',
  relation: 'Relation',
  outlier: 'Outlier',
  spike: 'Spike',
  repeated_text: 'Repeated text',
  target: 'Who to ask',
  pattern: 'Common values',
};

const ACTION_NAMES: Record<string, string> = {
  explain: 'Leads to: an explanation',
  check: 'Leads to: a data check',
  segment: 'Leads to: a customer or item segment',
  program: 'Leads to: a program',
};

export function nameKind(kind: string): string {
  return KIND_NAMES[kind] ?? kind;
}

const MINING_POLL_MS = 10_000;

function MiningNote({ mining, minedAt }: { mining: boolean; minedAt?: string }) {
  if (!mining) return minedAt ? <p className="muted">Mined {new Date(minedAt).toLocaleString()}.</p> : null;
  return (
    <p role="status">
      CEAP is mining this data again because a table has a new version. This takes up to a minute; the page updates by
      itself.{minedAt ? ' Until then you see the questions from the previous version.' : ''}
    </p>
  );
}

export function useQuestions(id: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['questions', id],
    queryFn: async () => readData(await api.GET('/datasets/{id}/questions', { params: { path: { id } } })),
    staleTime: 5 * 60 * 1000,
    refetchInterval: (query) => (query.state.data?.status === 'mining' ? MINING_POLL_MS : false),
  });
}

export function isRateChart(q: DataQuestion): boolean {
  return q.kind === 'relation' && q.chart.every((b) => b.value >= 0 && b.value <= 1) && q.chart.some((b) => !Number.isInteger(b.value));
}

const LONG_NUMBER = /\b\d+(?:\.\d+)?E[+-]?\d+\b|\b\d{4,}\.\d+\b|\b\d{5,}\b/g;
const QUOTED = /("[^"]*"|\u201c[^\u201d]*\u201d)/;

export function formatNumbers(text: string): string {
  return text.split(QUOTED).map((part, i) => (i % 2 === 1 ? part : part.replace(LONG_NUMBER, (n) => count(Number(n))))).join('');
}

function QuestionChart({ q }: { q: DataQuestion }) {
  const colors = useChartColors();
  if (q.chart.length < 2) return null;
  const values = q.chart.map((b) => ({ value: b.label, count: b.value }));
  const format = isRateChart(q) ? percent : undefined;
  return <Chart option={buildTopValuesOption(values, colors, format)} label={formatNumbers(q.finding)} height={q.chart.length * 26 + 30} />;
}

function draftFor(datasetId: string, next: DataQuestion['next']): Draft {
  if (next.spec && next.gaps) return { step: 2, datasetId, template: next.template, specYaml: next.spec, gapsSql: next.gaps };
  return next.template ? { step: 1, datasetId, template: next.template } : { step: 1, datasetId, goal: next.goal ?? '' };
}

export function openNext(datasetId: string, next: DataQuestion['next'], navigate: (to: string) => void): void {
  if (next.kind === 'program') {
    saveDraft(draftFor(datasetId, next));
    navigate('/programs/new');
    return;
  }
  if (next.kind === 'check') {
    navigate(`/data/${datasetId}?tab=checks`);
    return;
  }
  document.querySelector('[aria-label="What your data is missing"]')?.scrollIntoView({ behavior: 'smooth' });
}

const NEXT_ICONS: Record<string, 'add' | 'check' | 'person'> = { program: 'add', check: 'check', request: 'person' };

function NextAction({ datasetId, q }: { datasetId: string; q: DataQuestion }) {
  const navigate = useNavigate();
  const next = q.next;
  if (!next?.label) return null;
  return (
    <div>
      {next.rule && <p>Proposed check: <code>{next.rule}</code> must hold for every row.</p>}
      <Button variant="outlined" icon={NEXT_ICONS[next.kind]} onClick={() => openNext(datasetId, next, navigate)}>{next.label}</Button>
    </div>
  );
}

function useAcceptDrill(id: string) {
  const api = useApi();
  const queries = useQueryClient();
  return useMutation({
    mutationFn: async (n: number) => readData(await api.POST('/datasets/{id}/questions/{n}/drill', { params: { path: { id, n } } })),
    onSuccess: (d) => queries.setQueryData(['questions', id], d),
  });
}

function DrillDown({ q, n, datasetId }: { q: DataQuestion; n: number; datasetId: string }) {
  const accept = useAcceptDrill(datasetId);
  const d = q.drill;
  if (!d) return null;
  return (
    <div className="question-drill">
      <p>Proposed next query: count the {plainWords(d.dataset)} rows {lowerFirst(ruleWords(d.filter).replace(/\.$/, ''))}, by {plainWords(d.groupBy)}.</p>
      {d.acceptedAt ? (
        <table aria-label={`Drill-down of question ${n + 1}`}>
          <thead><tr><th>{d.groupBy}</th><th>Rows</th></tr></thead>
          <tbody>{d.rows.map((r) => <tr key={r[0]}><td>{r[0]}</td><td>{r[1]}</td></tr>)}</tbody>
        </table>
      ) : (
        <Button variant="outlined" icon="check" disabled={accept.isPending} onClick={() => accept.mutate(n)}>Run this query</Button>
      )}
      {accept.error && <ErrorState error={accept.error} />}
    </div>
  );
}

function QuestionItem({ q, n, datasetId }: { q: DataQuestion; n: number; datasetId: string }) {
  return (
    <li className="question">
      <h3>{formatNumbers(q.worded ?? q.question)}</h3>
      {q.worded && <p className="question-mined">Mined as: {formatNumbers(q.question)}</p>}
      <p>{formatNumbers(q.finding)}</p>
      <p>
        <Chip>{nameKind(q.kind)}</Chip> <Chip>{ACTION_NAMES[q.action] ?? q.action}</Chip>
      </p>
      <QuestionChart q={q} />
      {q.pin && (
        <p className="question-source">
          <SourceButton pin={q.pin} label="Source of this fact" />
          {q.chart.length > 0 && <PinToReport block={{ kind: 'chart', pin: q.pin, label: q.question, chart: { title: formatNumbers(q.question), pin: q.pin, note: formatNumbers(q.finding), bars: q.chart.map((b) => ({ label: b.label, value: b.value })) } }} />}
        </p>
      )}
      {q.sql !== '' && (
        <details>
          <summary>SQL behind this answer</summary>
          <pre>{q.sql}</pre>
        </details>
      )}
      <DrillDown q={q} n={n} datasetId={datasetId} />
      <NextAction datasetId={datasetId} q={q} />
    </li>
  );
}

function QuestionsFailed({ error, status }: { error: unknown; status?: string }) {
  if (status !== undefined && status !== 'CONFIRMED') return <NotReady what="The questions" failed titled />;
  return <ErrorState error={error} />;
}

export function DatasetQuestions({ id }: { id: string }) {
  const { data, isPending, error } = useQuestions(id);
  const status = useDataset(id).data?.schema.status;
  const title = 'Questions CEAP asked about this data';
  if (isPending) return <Card title={title}><Skeleton lines={4} /></Card>;
  if (error || !data) return <Card title={title}><QuestionsFailed error={error} status={status} /></Card>;
  const tables = data.reads.map((r) => `${r.dataset} v${r.version}`).join(', ');
  return (
    <Card title={title}>
      <p>
        CEAP looked for notable facts in the data itself: values that hold most rows, dates in the wrong order, scores that move
        with delivery time, and rows far from the rest. It read {tables} and ran {data.probes} queries. Every number comes from
        those queries.
      </p>
      <MiningNote mining={data.status === 'mining'} minedAt={data.minedAt} />
      {data.questions.length === 0 && data.status === 'mining' ? null : data.questions.length === 0 ? <p>No fact stood out strongly enough to ask about.</p> : (
        <ol className="questions">{data.questions.map((q, n) => <QuestionItem key={q.question} q={q} n={n} datasetId={id} />)}</ol>
      )}
    </Card>
  );
}
