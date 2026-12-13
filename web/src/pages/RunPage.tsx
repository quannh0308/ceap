import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Link, useParams } from 'react-router-dom';
import { useApi, useAppConfig } from '../api/context';
import { buildTraceUrl } from '../config';
import { readSpec, useProgram, useRun, type Run } from '../api/queries';
import { describeError, readData } from '../api/result';
import type { components } from '../api/schema';
import { cents, count, money, percent } from '../lib/format';
import { actedHeading, buildActedSegments, buildEligibleSegments, eligibleHeading, countNotEligible, goalTitle } from '../lib/sentences';
import { label, readableName } from '../lib/words';
import { Button } from '../ui/Button';
import { Funnel } from '../ui/Charts';
import { Chip, StatusChip } from '../ui/Chip';
import { DataTable, type Column } from '../ui/DataTable';
import { Icon } from '../ui/Icon';
import { Banner, Card, ErrorState, PageHeader, Skeleton } from '../ui/Surfaces';
import { useSnackbar } from '../ui/Snackbar';
import { IdText, RelativeTime } from '../ui/Text';
import { RunHandOffCard } from './HandOffCard';

type Preview = components['schemas']['Preview'];
type SampleGap = Preview['sample'][number];

class ForbiddenError extends Error {}

export function buildStats(run: Run, preview: Preview) {
  const acted = Object.entries(preview.proposed).reduce((n, [k, v]) => (k === 'none' ? n : n + v), 0);
  return [
    { label: 'Missing values found', value: count(preview.gapsFound), caption: `In ${count(preview.datasetRows)} rows of data.` },
    { label: 'Could act on', value: count(preview.eligibleGaps), caption: `${count(countNotEligible(preview))} were left out by the program's rules.` },
    { label: run.mode === 'live' ? 'Acted on' : 'Would act on', value: count(acted), caption: 'Records that got an action.' },
    { label: 'Cost', value: money(preview.cost.usd), caption: describeCost(preview.cost.modelUsd) },
    ...buildOnlineStat(preview.cost.online),
  ];
}

export function buildOnlineStat(online?: Preview['cost']['online']) {
  if (!online) return [];
  const caption = `Estimated cost a month to score each new record as it arrives, for ${count(online.scoresPerMonth)} records a month (as many as the dataset holds now).`;
  return [{ label: 'Online scoring', value: online.usdPerMonth < 0.01 ? 'Under $0.01' : money(online.usdPerMonth), caption }];
}

function describeCost(modelUsd?: number): string {
  if (!modelUsd) return 'Estimated cloud cost of this run.';
  return `Estimated cloud cost of this run. Includes ${cents(modelUsd)} for the language models.`;
}

function ActionChip({ gap }: { gap: SampleGap }) {
  if (!gap.eligible) return <Chip>Left out by a rule</Chip>;
  if (!gap.proposed || gap.proposed === 'none') return <Chip tone="warning">{label('none')}</Chip>;
  return <Chip tone="primary">{label(gap.proposed)}</Chip>;
}

const SAMPLE_COLUMNS: Column<SampleGap>[] = [
  { key: 'record', header: 'Record', render: (g) => (g.subject.length > 12 ? <IdText id={g.subject} what="record key" /> : g.subject) },
  { key: 'missing', header: 'What was missing', render: (g) => g.field.replace(/_/g, ' ') },
  { key: 'action', header: 'Action', render: (g) => <ActionChip gap={g} /> },
  { key: 'change', header: 'What CEAP would do', render: (g) => <ChangeCell gap={g} /> },
];

function ChangeCell({ gap }: { gap: SampleGap }) {
  if (!gap.citations?.length) return <>{describeChange(gap)}</>;
  return (
    <>
      {describeChange(gap)}
      <ul className="citations" aria-label={`Passages for ${gap.subject}`}>{gap.citations.map((c) => <li key={c}>{c}</li>)}</ul>
    </>
  );
}

export function describeChange(g: SampleGap): string {
  if (g.proposed === 'auto_fill' && g.value) return `Fill in \u201c${g.value}\u201d`;
  if (g.proposed === 'enrich' && g.value) return `Fill in \u201c${g.value}\u201d from your reference text`;
  if (g.proposed === 'enrich') return 'Fill it from your reference text when a passage says';
  if (g.proposed === 'ask' && g.question) return `Ask \u201c${g.question}\u201d`;
  return '--';
}

async function decideRun(api: ReturnType<typeof useApi>, id: string, decision: 'approve' | 'reject') {
  const result = await api.POST('/runs/{id}/approve', { params: { path: { id } }, body: { decision } });
  if (result.response.status === 403) throw new ForbiddenError(describeError(result));
  return readData(result);
}

function ApproveBar({ runId }: { runId: string }) {
  const api = useApi();
  const client = useQueryClient();
  const snack = useSnackbar();
  const decide = useMutation({
    mutationFn: (decision: 'approve' | 'reject') => decideRun(api, runId, decision),
    onSuccess: (r) => { snack(r.status === 'rejected' ? 'Run rejected. Nothing was sent.' : 'Run approved. CEAP is acting now.'); void client.invalidateQueries({ queryKey: ['run', runId] }); },
  });
  const forbidden = decide.error instanceof ForbiddenError;
  return (
    <div className="approve-bar" role="region" aria-label="Approval">
      <p>This is the first real run of the program. Nothing is sent until an approver says yes.</p>
      <div className="toolbar">
        <Button variant="outlined" disabled={forbidden || decide.isPending} onClick={() => decide.mutate('reject')}>Reject</Button>
        <Button disabled={forbidden || decide.isPending} onClick={() => decide.mutate('approve')}>Approve</Button>
      </div>
      {forbidden && <Banner tone="warning" icon="person">Only the approvers named on this program can approve it. Ask one of them.</Banner>}
      {decide.isError && !forbidden && <ErrorState error={decide.error} />}
    </div>
  );
}

function RunBody({ run, preview }: { run: Run; preview: Preview }) {
  const kinds = Object.entries(preview.proposed).filter(([k, v]) => k !== 'none' && v > 0);
  return (
    <>
      {run.mode === 'dry_run' && <Banner tone="info" icon="info">Nothing was changed. This practice run only counts what a real run would do.</Banner>}
      <ul aria-label="Key numbers" className="stat-tiles">
        {buildStats(run, preview).map((s) => (
          <li key={s.label} className="stat-tile"><span className="stat-label">{s.label}</span><span className="stat-value">{s.value}</span><span className="stat-caption">{s.caption}</span></li>
        ))}
      </ul>
      <Card title="Where the records went">
        <Funnel label="Records CEAP could act on" heading={eligibleHeading(preview)} segments={buildEligibleSegments(preview)} />
        {run.counts && <Funnel label="What happened to them" heading={actedHeading(preview)} segments={buildActedSegments(preview, run.counts)} />}
        {(run.counts?.overRateLimit ?? 0) > 0 && (
          <p>Over the rate limit: {count(run.counts?.overRateLimit ?? 0)} waited for their turn on the channel. None were dropped.</p>
        )}
      </Card>
      <Card title="What it did">
        <ul className="chip-row">{kinds.map(([k, v]) => <li key={k}><Chip tone="primary">{label(k)}: {count(v)}</Chip></li>)}</ul>
      </Card>
      <GroundedCard run={run} />
      <RunHandOffCard run={run} />
      <Card title="Example records">
        <DataTable caption="Example records" columns={SAMPLE_COLUMNS} rows={preview.sample} rowKey={(g) => g.gapId} empty="This run has no example records." />
      </Card>
    </>
  );
}

type Enrich = NonNullable<Run['enrich']>;

function sumMasked(checks: Enrich['masked']) {
  return checks.reduce((t, m) => ({ filled: t.filled + m.filled, correct: t.correct + m.correct }), { filled: 0, correct: 0 });
}

export function describeGrounded(run: Run, enrich: Enrich): string[] {
  const lines: string[] = [];
  const g = sumMasked(enrich.masked);
  lines.push(g.filled > 0
    ? `Masked check: ${count(g.correct)} of the ${count(g.filled)} hidden values it filled were right (${percent(g.correct / g.filled)}).`
    : 'No hidden value was checked yet.');
  const a = run.autofill ? sumMasked(run.autofill.masked) : undefined;
  if (a && a.filled > 0) lines.push(`Exact match from other rows: ${percent(a.correct / a.filled)} right on ${count(a.filled)} hidden values.`);
  lines.push(`${count(enrich.calls)} model calls cost ${cents(enrich.spentUsd)}.`);
  if (enrich.estimatedUsd > 0 && enrich.costPerCallUsd > 0) {
    const calls = Math.round(enrich.estimatedUsd / enrich.costPerCallUsd);
    lines.push(`A real run would cost about ${cents(enrich.estimatedUsd)} for ${count(calls)} calls, under the daily cap of ${cents(enrich.capUsd)}.`);
  }
  if (enrich.overBudget > 0) lines.push(`${count(enrich.overBudget)} were over today\u2019s budget and went to the next action.`);
  return lines;
}

function GroundedCard({ run }: { run: Run }) {
  const enrich = run.enrich;
  if (!enrich) return null;
  const reasons = Object.entries(enrich.noFill).filter(([, n]) => n > 0);
  return (
    <Card title="Filled from reference text">
      {describeGrounded(run, enrich).map((line) => <p key={line}>{line}</p>)}
      {reasons.length > 0 && (
        <ul className="chip-row" aria-label="Why some were not filled">{reasons.map(([k, n]) => <li key={k}><Chip>{count(n)} {label(k)}</Chip></li>)}</ul>
      )}
    </Card>
  );
}

function TraceLink({ runId }: { runId: string }) {
  const url = buildTraceUrl(useAppConfig(), runId);
  if (!url) return null;
  return <a href={url} target="_blank" rel="noopener noreferrer">Open the trace</a>;
}

function RunView({ run }: { run: Run }) {
  const program = useProgram(run.programId);
  const title = program.data ? goalTitle(readSpec(program.data.specYaml)) : readableName(run.programId);
  return (
    <div className="page">
      <Link to={`/programs/${run.programId}?tab=runs`} className="back-link"><Icon name="back" size={18} /> {readableName(run.programId)}</Link>
      <PageHeader title={<>{title}: {label(run.mode)}, <RelativeTime iso={run.startedAt} /></>}>
        <div className="chip-row"><StatusChip status={run.status} /><span className="muted">Run <IdText id={run.runId} what="run id" /></span><TraceLink runId={run.runId} /></div>
      </PageHeader>
      {run.status === 'running' && <Skeleton label="The run is working" />}
      {run.error && <ErrorState error={new Error(run.error.message)} />}
      {run.preview && <RunBody run={run} preview={run.preview} />}
      {run.status === 'awaiting_approval' && <ApproveBar runId={run.runId} />}
    </div>
  );
}

export function RunPage() {
  const { id = '' } = useParams();
  const run = useRun(id, useAppConfig().pollMs ?? 5000);
  if (run.isPending) return <div className="page"><Skeleton /></div>;
  if (run.isError) return <div className="page"><ErrorState error={run.error} onRetry={() => void run.refetch()} /></div>;
  return <RunView run={run.data} />;
}
