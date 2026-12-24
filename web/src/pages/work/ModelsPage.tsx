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
import { kindWords, VERDICT_TONES, VERDICT_WORDS } from './ModelViewPage';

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

/** modelLink is where a Models row opens: the model's own page. */
export function modelLink(row: ModelRow): string {
  return `/models/${encodeURIComponent(row.ref)}`;
}

function VerdictChip({ row }: { row: ModelRow }) {
  if (!row.verdictState) return null;
  return <><Chip tone={VERDICT_TONES[row.verdictState]}>{VERDICT_WORDS[row.verdictState]}</Chip><br /></>;
}

function Row({ row }: { row: ModelRow }) {
  return (
    <tr>
      <td data-l="Model">
        <Link to={modelLink(row)}><strong>{readableName(row.name)}</strong></Link> <span className="muted">· {kindWords(row.kind)}</span>
        <br /><span className="muted">{row.purpose ?? describeWhere(row)}</span>
      </td>
      <td data-l="Against its baseline" className="verdict"><VerdictChip row={row} /><Verdict row={row} /></td>
      <td data-l="What decides">{DECIDER_WORDS[row.decider]}</td>
      <td data-l="At stake"><Stake row={row} /></td>
      <td data-l="Health"><Health row={row} /></td>
      <td data-l="Used by">{usedWords(row)}<br /><Link to={row.link} className="muted">{row.family ? familyName(row.family) : 'Program'}</Link></td>
      <td data-l="Memo"><MakeMemo row={row} /></td>
    </tr>
  );
}

function usedWords(row: ModelRow): string {
  const drives = (row.drives ?? []).map((d) => d.title);
  if (row.used === 0) return 'Nothing uses it yet';
  if (drives.length > 0) return drives.join(', ');
  return row.used ? `${row.used} ${row.used === 1 ? 'use' : 'uses'}` : '';
}

const VERDICT_ORDER = ['loses', 'even', 'not_trained', 'no_baseline', 'beats'];
const HEALTH_ORDER = ['attention', 'watch', 'not_monitored', 'healthy'];

export type ModelSort = 'stake' | 'verdict' | 'health' | 'name' | 'data';

const rank = (order: string[], v?: string) => (v && order.includes(v) ? order.indexOf(v) : order.length);

/** sortModels orders the rows by the chosen column; stake keeps the server's order, the most at stake first. */
export function sortModels(rows: ModelRow[], by: ModelSort): ModelRow[] {
  const out = [...rows];
  const name = (r: ModelRow) => readableName(r.name).toLowerCase();
  if (by === 'verdict') out.sort((a, b) => rank(VERDICT_ORDER, a.verdictState) - rank(VERDICT_ORDER, b.verdictState) || name(a).localeCompare(name(b)));
  if (by === 'health') out.sort((a, b) => rank(HEALTH_ORDER, a.health.state) - rank(HEALTH_ORDER, b.health.state) || name(a).localeCompare(name(b)));
  if (by === 'name') out.sort((a, b) => name(a).localeCompare(name(b)));
  if (by === 'data') out.sort((a, b) => (a.family ?? '').localeCompare(b.family ?? '') || name(a).localeCompare(name(b)));
  return out;
}

function ModelTable({ rows, groups }: { rows: ModelRow[]; groups?: UnitGroup[] }) {
  return (
    <table className="stack">
      <thead><tr><th>Model</th><th>Against its baseline</th><th>What decides</th><th>At stake</th><th>Health</th><th>Used by</th><th><span className="visually-hidden">Memo</span></th></tr></thead>
      <tbody><GroupedRows items={rows} groups={groups} /></tbody>
    </table>
  );
}

function Overview({ rows }: { rows: ModelRow[] }) {
  const n = (state: string) => rows.filter((r) => r.verdictState === state).length;
  const parts = [`${rows.length} ${rows.length === 1 ? 'model' : 'models'}`, `${n('beats')} beat their baseline`, `${n('even')} not clearly better`, `${n('loses')} lose to it`, `${n('not_trained')} not trained yet`];
  return <p className="models-overview">{parts.join(' · ')}.</p>;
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
      <th colSpan={7} scope="colgroup">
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

function SortPicker({ sort, onSort }: { sort: ModelSort; onSort: (s: ModelSort) => void }) {
  return (
    <p className="models-tools">
      <label>Sort by <select value={sort} onChange={(e) => onSort(e.target.value as ModelSort)}>
        <option value="stake">most at stake</option>
        <option value="verdict">against its baseline, losses first</option>
        <option value="health">health, attention first</option>
        <option value="name">name</option>
        <option value="data">data</option>
      </select></label>
    </p>
  );
}

function ShownModels({ rows, groups }: { rows: ModelRow[]; groups?: UnitGroup[] }) {
  const [sort, setSort] = useState<ModelSort>('stake');
  if (rows.length === 0) return null;
  return (
    <Card label="Models">
      <Overview rows={rows} />
      <SortPicker sort={sort} onSort={setSort} />
      <ModelTable rows={sortModels(rows, sort)} groups={sort === 'stake' ? groups : undefined} />
      <p className="muted">Health comes from the monitor, which checks each new data version against the data the model learned on.</p>
    </Card>
  );
}

function FoldedModels({ rows }: { rows: ModelRow[] }) {
  if (rows.length === 0) return null;
  return (
    <details className="fold">
      <summary className="fold-summary">Test and hidden models ({rows.length})</summary>
      <div className="fold-body">
        <ModelTable rows={rows} />
        <ul className="plain-list">{rows.map((r) => <li key={r.ref}>{readableName(r.name)}: folded because {r.foldReason}.</li>)}</ul>
      </div>
    </details>
  );
}

function ProgramFold() {
  const [showPrograms, setShowPrograms] = useState(false);
  return (
    <details className="fold" onToggle={(e) => setShowPrograms(e.currentTarget.open)}>
      <summary className="fold-summary">Program models: details and Train now</summary>
      <div className="fold-body">{showPrograms && <ProgramModels />}</div>
    </details>
  );
}

const SUBTITLE = 'Every model CEAP learned: the models that predict an outcome first, each with what it predicts and for whom, how it does against the simple baseline it must beat, its health and what uses it, then the models that find things in each dataset (forecast, groups, unusual days, what changed). Open a model for its chart, what drives it, its versions and where it came from. At stake is how many outcomes the action the model ranks expects; only a test with a control group shows that the action works.';

export function ModelsPage() {
  const models = useModels(useUnit(), true);
  const items = models.data?.items ?? [];
  return (
    <div className="page">
      <PageHeader title="Model portfolio" subtitle={SUBTITLE} />
      {models.isPending && <Skeleton label="Listing every model" />}
      {models.isError && <ErrorState error={models.error} onRetry={() => void models.refetch()} />}
      {models.data && items.length === 0 && <EmptyState title="No outcome model yet" text="Open a dataset and press Learn on What CEAP learned." />}
      <ReplayNote data={models.data} />
      <ShownModels rows={items.filter((r) => !r.folded)} groups={models.data?.groups} />
      <FoldedModels rows={items.filter((r) => r.folded)} />
      <FinderRuns />
      <ProgramFold />
    </div>
  );
}
