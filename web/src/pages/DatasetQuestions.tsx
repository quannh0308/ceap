import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import Chart from '../ui/Chart';
import { buildTopValuesOption } from '../ui/chartOptions';
import { useChartColors } from '../ui/chartTheme';
import { Chip } from '../ui/Chip';
import { Card, ErrorState, Skeleton } from '../ui/Surfaces';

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

function useQuestions(id: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['questions', id],
    queryFn: async () => readData(await api.GET('/datasets/{id}/questions', { params: { path: { id } } })),
    staleTime: 5 * 60 * 1000,
    refetchInterval: (query) => (query.state.data?.status === 'mining' ? MINING_POLL_MS : false),
  });
}

function QuestionChart({ q }: { q: DataQuestion }) {
  const colors = useChartColors();
  if (q.chart.length < 2) return null;
  const values = q.chart.map((b) => ({ value: b.label, count: b.value }));
  return <Chart option={buildTopValuesOption(values, colors)} label={q.finding} height={q.chart.length * 26 + 30} />;
}

function QuestionItem({ q }: { q: DataQuestion }) {
  return (
    <li className="question">
      <h3>{q.question}</h3>
      <p>{q.finding}</p>
      <p>
        <Chip>{nameKind(q.kind)}</Chip> <Chip>{ACTION_NAMES[q.action] ?? q.action}</Chip>
      </p>
      <QuestionChart q={q} />
      {q.sql !== '' && (
        <details>
          <summary>SQL behind this answer</summary>
          <pre>{q.sql}</pre>
        </details>
      )}
      {q.action === 'program' && <Link to="/programs/new">Start a program from this</Link>}
    </li>
  );
}

export function DatasetQuestions({ id }: { id: string }) {
  const { data, isPending, error } = useQuestions(id);
  const title = 'Questions CEAP asked about this data';
  if (isPending) return <Card title={title}><Skeleton lines={4} /></Card>;
  if (error || !data) return <Card title={title}><ErrorState error={error} /></Card>;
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
        <ol className="questions">{data.questions.map((q) => <QuestionItem key={q.question} q={q} />)}</ol>
      )}
    </Card>
  );
}
