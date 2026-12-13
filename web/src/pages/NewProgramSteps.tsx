import { Link } from 'react-router-dom';
import { readSpec, useApps, useDatasets, useProgramActions, useRun, type ProgramSpec } from '../api/queries';
import { useAppConfig } from '../api/context';
import { useSession } from '../auth/session';
import { canApproveRuns, readClaims } from '../lib/access';
import { listInstalledTemplates } from '../lib/apps';
import { pickTemplates } from '../lib/tiers';
import type { Draft } from '../lib/draft';
import { count, percent } from '../lib/format';
import { describeAction, describeBudget, readActionKinds } from '../lib/goal';
import { buildEligibleSegments, eligibleHeading, describeFunnel, goalTitle } from '../lib/sentences';
import { label, readableName } from '../lib/words';
import { LinkButton } from '../ui/Button';
import { Funnel } from '../ui/Charts';
import { Chip, StatusChip } from '../ui/Chip';
import { Banner, Card, EmptyState, ErrorState, Skeleton } from '../ui/Surfaces';
import { ConnectActions } from './ConnectActions';
import { useInsights } from './DatasetStory';
import { StartRealRun } from './ProgramRuns';

export const GOAL_EXAMPLES = ['Every product should have a description', 'Every delivered order should get a review', 'Every payment should be checked for fraud'];

type Update = (patch: Partial<Draft>) => void;

export function ChooseData({ draft, update }: { draft: Draft; update: Update }) {
  const datasets = useDatasets();
  if (datasets.isPending) return <Skeleton />;
  if (datasets.isError) return <ErrorState error={datasets.error} onRetry={() => void datasets.refetch()} />;
  const items = datasets.data.items;
  return (
    <>
      {items.length === 0 && <EmptyState title="No data yet" text="Upload a file first; it takes a minute." />}
      <ul className="card-grid" aria-label="Your data">
        {items.map((d) => (
          <li key={d.id}>
            <button type="button" className="choice-card" aria-pressed={draft.datasetId === d.id} onClick={() => update({ datasetId: d.id })}>
              <h3>{readableName(d.id)}</h3>
              <p>{count(d.rowCount)} rows</p>
              <StatusChip status={d.status} />
            </button>
          </li>
        ))}
      </ul>
      <LinkButton to="/data/new" variant="outlined" icon="upload">Upload a file</LinkButton>
    </>
  );
}

function Templates({ draft, update }: { draft: Draft; update: Update }) {
  const apps = useApps();
  const insights = useInsights(draft.datasetId ?? '', Boolean(draft.datasetId));
  const templates = pickTemplates(listInstalledTemplates(apps.data?.items ?? []), insights.data?.valueTiers);
  if (templates.length === 0) return <p className="muted">Apps can add ready-made programs. <Link to="/apps">Find them in Apps.</Link></p>;
  return (
    <ul className="card-grid" aria-label="Ready-made programs">
      {templates.map((t) => (
        <li key={t.name}>
          <button type="button" className="choice-card" aria-pressed={draft.template === t.name} onClick={() => update({ template: draft.template === t.name ? undefined : t.name })}>
            <h3>{t.title}</h3>
            <p className="muted">{t.note}</p>
          </button>
        </li>
      ))}
    </ul>
  );
}

export function DescribeGoal({ draft, update }: { draft: Draft; update: Update }) {
  return (
    <>
      <label className="field">Your goal in one sentence
        <textarea value={draft.goal ?? ''} maxLength={500} disabled={Boolean(draft.template)} onChange={(e) => update({ goal: e.target.value })} />
      </label>
      <ul className="chip-row" aria-label="Examples">
        {GOAL_EXAMPLES.map((g) => <li key={g}><Chip onClick={() => update({ goal: g, template: undefined })} selected={draft.goal === g}>{g}</Chip></li>)}
      </ul>
      <h3>Or start from a ready-made program</h3>
      <Templates draft={draft} update={update} />
    </>
  );
}

export function describeMissing(spec: ProgramSpec): string {
  const excluded = (spec.eligibility?.exclude ?? []).map((e) => label(`exclude:${e}`).toLowerCase());
  const record = (spec.subject ?? 'record').replace(/_/g, ' ');
  return `A ${record} that misses its goal${excluded.length > 0 ? `, except ${excluded.join(', ')}` : ''}`;
}

export function describeLimits(spec: ProgramSpec): string {
  const budgets = Object.entries(spec.arbitration?.budget ?? {}).map(([k, v]) => describeBudget(k, v));
  return budgets.join(', ') || 'None';
}

export function CheckPlan({ draft, problems }: { draft: Draft; problems: string[] }) {
  const spec = readSpec(draft.specYaml);
  return (
    <>
      <Card title={goalTitle(spec)} variant="filled">
        <dl className="facts">
          <div><dt>What counts as missing</dt><dd>{describeMissing(spec)}</dd></div>
          <div><dt>What CEAP may do, in order</dt><dd>{(spec.actions ?? []).map(describeAction).join(', then ') || 'Nothing yet'}</dd></div>
          <div><dt>Limits</dt><dd>{describeLimits(spec)}</dd></div>
          <div><dt>Control group</dt><dd>{percent(Number(spec.holdout ?? 0))} of records are left alone to measure the effect</dd></div>
        </dl>
      </Card>
      {problems.map((p) => <Banner key={p} tone="warning" icon="error">{p}</Banner>)}
      <details><summary>Show the files</summary><pre>{draft.specYaml}</pre><pre>{draft.gapsSql}</pre></details>
    </>
  );
}

export function PracticeResult({ runId }: { runId: string }) {
  const run = useRun(runId, useAppConfig().pollMs ?? 2000);
  if (!run.data || run.data.status === 'running') return <Skeleton label="The practice run is working" />;
  if (run.data.error) return <ErrorState error={new Error(run.data.error.message)} />;
  if (!run.data.preview) return null;
  return (
    <>
      <Banner tone="info" icon="info">Nothing was changed. This only counts what a real run would do.</Banner>
      <p>{describeFunnel(run.data.preview)}</p>
      <Funnel label="Records CEAP could act on" heading={eligibleHeading(run.data.preview)} segments={buildEligibleSegments(run.data.preview)} />
      <Link to={`/runs/${runId}`}>See the example records</Link>
    </>
  );
}

export function ConnectStep({ draft }: { draft: Draft }) {
  if (!draft.programId) return null;
  return <ConnectActions id={draft.programId} kinds={readActionKinds(readSpec(draft.specYaml))} />;
}

function StartAction({ programId, title, approvers, practiceRunId }: { programId: string; title: string; approvers: string[]; practiceRunId?: string }) {
  const { idToken } = useSession();
  const { demo } = useAppConfig();
  const practice = useRun(practiceRunId ?? '');
  if (!canApproveRuns(readClaims(idToken), approvers, demo)) {
    return <Banner tone="warning" icon="person">Only {approvers.join(', ')} can start the first real run of this program. Send them the link to this program.</Banner>;
  }
  return <StartRealRun id={programId} title={title} latestPractice={practice.data} />;
}

export function StartStep({ draft }: { draft: Draft }) {
  const config = useProgramActions(draft.programId ?? '');
  if (!draft.programId || config.isPending) return <Skeleton />;
  return (
    <>
      <CheckPlan draft={draft} problems={[]} />
      <StartAction programId={draft.programId} title={goalTitle(readSpec(draft.specYaml))} approvers={config.data?.ask?.approvers ?? []} practiceRunId={draft.practiceRunId} />
    </>
  );
}
