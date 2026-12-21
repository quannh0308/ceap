import { useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { readSpec, useProgramIds, usePrograms } from '../../api/queries';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { Banner, Card, EmptyState, ErrorState, PageHeader, Skeleton } from '../../ui/Surfaces';
import { ModelCard } from '../ModelCard';
import { FinderRuns } from './FinderRuns';
import { useOpenSource } from './SourcePanel';
import { HEALTH_WORDS, useCreateMemo, useModels, type ModelRow, type UnitGroup } from './docQueries';
import { useUnit } from '../../lib/unit';
import { familyName, readableName } from '../../lib/words';

function Stake({ row }: { row: ModelRow }) {
  const open = useOpenSource();
  if (!row.atStake.pin) return <span>{row.atStake.text}</span>;
  return <button type="button" className="pin-value" onClick={() => open(row.atStake.pin!)} aria-label={`${row.atStake.text}: show the source`}>{row.atStake.text}</button>;
}

function MakeMemo({ row }: { row: ModelRow }) {
  const create = useCreateMemo();
  const go = useNavigate();
  if (row.path !== 'learned' || !row.family) return null;
  return <Button variant="text" disabled={create.isPending} onClick={() => create.mutate({ kind: 'model', family: row.family!, id: row.name }, { onSuccess: (m) => go(`/reports/memos/${m.id}`) })}>Make a memo</Button>;
}

const DECIDER_WORDS: Record<string, string> = { rule: 'the rule', model: 'the model', none: 'nothing yet' };

function describeWhere(row: ModelRow): string {
  const drives = (row.drives ?? []).map((d) => d.title).join(', ');
  return `${row.family ? familyName(row.family) : `program ${readableName(row.program ?? '')}`} · ${row.outcome}${drives ? ` · drives ${drives}` : ''}`;
}

function Verdict({ row }: { row: ModelRow }) {
  const flag = !row.trust.trusted && row.trust.flags.length > 0 && row.health.state !== 'attention' ? row.trust.flags[0] : '';
  return <>{row.verdict}{flag && <span className="muted"> Labels: {flag}.</span>}</>;
}

/** plainHealth rewrites the monitor's line in words: a planted shift reads as a test shift, PSI as a drift score with its line, column names as words. */
export function plainHealth(text: string): string {
  let explained = false;
  return text
    .replace(/\(planted: (a test copy[^)]*)\)/g, '($1)')
    .replace(/\(planted: ([^)]*)\)/g, (_, what: string) => `(a test shift CEAP added on purpose: ${what})`)
    .replace(/PSI (\d+(?:\.\d+)?)/g, (_, v: string) => {
      if (explained) return `drift score ${v}`;
      explained = true;
      return `drift score ${v} (0.2 or more counts as drifted)`;
    })
    .replace(/\b([a-z]+(?:_[a-z0-9]+)+)\b/g, (w) => w.replace(/_/g, ' '));
}

const HEALTH_TONES: Record<string, 'error' | 'warning' | 'success' | 'neutral'> = { attention: 'error', watch: 'warning', healthy: 'success', not_monitored: 'neutral' };

/** healthLink is where a model's health chip opens: its health page once a health check ran on a data version, else
 * the model on its data's What CEAP learned page, so a model of a dataset's own outcome never opens a missing page. */
export function healthLink(row: ModelRow): string | undefined {
  if (row.path === 'learned' && row.health.dataVersion === undefined) return row.link;
  return row.health.link ?? undefined;
}

function Health({ row }: { row: ModelRow }) {
  const chip = <Chip tone={HEALTH_TONES[row.health.state]}>{HEALTH_WORDS[row.health.state]}</Chip>;
  const to = healthLink(row);
  return (
    <>
      {to ? <Link to={to} aria-label={`${HEALTH_WORDS[row.health.state]}: open the model health of ${row.name}`}>{chip}</Link> : chip}
      <br /><span className="muted">{plainHealth(row.health.reason)}</span>
      {row.health.next && <><br /><span><strong>Next:</strong> {plainHealth(row.health.next)}</span></>}
    </>
  );
}

function Row({ row }: { row: ModelRow }) {
  return (
    <tr>
      <td data-l="Verdict" className="verdict"><Verdict row={row} /></td>
      <td data-l="Model"><Link to={row.link}><strong>{readableName(row.name)}</strong></Link><br /><span className="muted">{describeWhere(row)}</span></td>
      <td data-l="What decides">{DECIDER_WORDS[row.decider]}</td>
      <td data-l="At stake"><Stake row={row} /></td>
      <td data-l="Health"><Health row={row} /></td>
      <td data-l="Memo"><MakeMemo row={row} /></td>
    </tr>
  );
}

function ProgramModels() {
  const { loading, ids } = useProgramIds(useUnit());
  const programs = usePrograms(ids);
  if (loading || programs.some((p) => p.isPending)) return <Skeleton />;
  const models = programs.flatMap((p) => {
    const spec = readSpec(p.data?.specYaml);
    return p.data && spec.rank?.model ? [{ name: spec.rank.model, programId: p.data.id, metric: spec.success ?? '', datasetId: p.data.datasetId }] : [];
  });
  if (models.length === 0) return <EmptyState title="No program models yet" text="A program can rank its records with a model. None does yet." />;
  return <>{models.map((m) => <ModelCard key={m.name} {...m} />)}</>;
}

function ReplayNote({ data }: { data?: { items: ModelRow[] } }) {
  const rows = data?.items ?? [];
  if (!rows.some((r) => /\((planted|replayed)/.test(r.health.reason))) return null;
  return <Banner tone="info" icon="info">Some health checks ran on replayed or planted data versions: the labels are real, only the arrival of versions is replayed, and the planted shift is labelled planted.</Banner>;
}

/** groupStake is a unit's at-stake line in words: a unit whose models no action uses yet has nothing at stake. */
export function groupStake(text: string): string {
  return text === 'nothing counted' ? 'nothing at stake yet: no action uses these models' : text;
}

function GroupHead({ group, only }: { group: UnitGroup; only: boolean }) {
  const open = useOpenSource();
  const where = only ? 'All models' : group.unitPath.join(' › ');
  return (
    <tr className="group-head">
      <th colSpan={6} scope="colgroup">
        {where} · {group.pin
          ? <button type="button" className="pin-value" onClick={() => open(group.pin!)} aria-label={`At stake per week of ${where}, ${group.text}: show the source`}>{group.text}</button>
          : <span className="muted">{groupStake(group.text)}</span>}
      </th>
    </tr>
  );
}

function GroupedRows({ items, groups }: { items: ModelRow[]; groups?: UnitGroup[] }) {
  if (!groups) return <>{items.map((r) => <Row key={r.ref} row={r} />)}</>;
  const byRef = new Map(items.map((r) => [r.ref, r]));
  return (
    <>
      {groups.map((g) => [
        <GroupHead key={`head-${g.unit}`} group={g} only={groups.length === 1} />,
        ...g.ids.flatMap((ref) => { const r = byRef.get(ref); return r ? [<Row key={r.ref} row={r} />] : []; }),
      ])}
    </>
  );
}

export function ModelsPage() {
  const models = useModels(useUnit(), true);
  const [showPrograms, setShowPrograms] = useState(false);
  return (
    <div className="page">
      <PageHeader title="Model portfolio" subtitle="Every model CEAP learned: the models that predict an outcome first, then the models that find things in each dataset (forecast, groups, unusual days, what changed). At stake is how many outcomes the action the model ranks expects: the people it reaches times each one's chance. It is not proof that the action works; only a test with a control group shows that." />
      {models.isPending && <Skeleton label="Listing every model" />}
      {models.isError && <ErrorState error={models.error} onRetry={() => void models.refetch()} />}
      {models.data && models.data.items.length === 0 && <EmptyState title="No outcome model yet" text="Open a dataset and press Learn on What CEAP learned." />}
      <ReplayNote data={models.data} />
      {models.data && models.data.items.length > 0 && (
        <Card label="Models">
          <table className="stack">
            <thead><tr><th>Verdict</th><th>Model</th><th>What decides</th><th>At stake</th><th>Health</th><th><span className="visually-hidden">Memo</span></th></tr></thead>
            <tbody><GroupedRows items={models.data.items} groups={models.data.groups} /></tbody>
          </table>
          <p className="muted">Rows with the most at stake come first. Health comes from the monitor, which checks each new data version against the data the model learned on; open it for the drift per feature.</p>
        </Card>
      )}
      <FinderRuns />
      <details className="fold" onToggle={(e) => setShowPrograms(e.currentTarget.open)}>
        <summary className="fold-summary">Program models: details and Train now</summary>
        <div className="fold-body">{showPrograms && <ProgramModels />}</div>
      </details>
    </div>
  );
}
