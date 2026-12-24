import { lazy, Suspense, useState } from 'react';
import { count, percent } from '../lib/format';
import { label, readableName } from '../lib/words';
import { columnName } from '../lib/plainWords';
import { Chip } from '../ui/Chip';
import { Skeleton } from '../ui/Surfaces';
import { describePersonal, exampleValue, sourceName } from './DatasetColumns';
import { useQuestions } from './DatasetQuestions';
import { useDisabledDefaults } from './DefaultAppNotes';
import { percentOf } from './GroupRoles';
import type { ColumnProfile, Dataset } from './schemaForm';

export function describeDistinct(c: { distinctCount: number; rowCount: number; nullCount?: number }): string {
  const exact = c.distinctCount <= 1000;
  return `${exact ? '' : 'about '}${count(c.distinctCount)} different values`;
}

const ColumnDetailChart = lazy(() => import('./ColumnDetailChart'));

const TAGGED_BY: Record<string, string> = { rules: 'rules', embedding: 'similar columns', llm: 'the language model', pack: 'the pack' };

type TaggedRole = { column: string; role: string; confidence: number; source: string };

export function isAllUnique(c: ColumnProfile): boolean {
  if (c.nonNullCount < 2 || c.histogram || (c.rowsPerDay && c.rowsPerDay.length > 0)) return false;
  const top = c.topValues ?? [];
  return top.length > 0 ? top.every((v) => v.count === 1) : c.distinctCount >= c.nonNullCount;
}

/** blanks are a column's empty rows, by the one meaning every page uses: null or a blank string. */
export function blanks(c: ColumnProfile): number {
  const blank = (c.topValues ?? []).find((v) => v.value.trim() === '');
  return c.nullCount + (blank?.count ?? 0);
}

export function emptyShare(c?: ColumnProfile): number {
  return c && c.rowCount > 0 ? blanks(c) / c.rowCount : 0;
}

function roleNames(schema: Dataset['schema'], column: string, tagged: TaggedRole[]): string[] {
  const own = [schema.entityKey.includes(column) && label('key'), schema.timeColumn === column && label('time'), schema.piiColumns.includes(column) && label('pii')].filter(Boolean) as string[];
  const seen = new Set(own.map((r) => r.toLowerCase()));
  return [...own, ...tagged.map((r) => label(r.role)).filter((r) => !seen.has(r.toLowerCase()))];
}

export function describeColumnFacts(c: ColumnProfile): string[] {
  const values = isAllUnique(c) ? `All values unique: no value repeats, so no value chart (${describeDistinct(c)}).` : `${describeDistinct(c)}.`;
  return [values, `${count(blanks(c))} of ${count(c.rowCount)} rows empty.`];
}

function PrivacyLine({ column, dataset, hidden }: { column: string; dataset: Dataset; hidden: boolean }) {
  const personal = (dataset.schema.personal ?? []).find((f) => f.column === column);
  if (personal) return <li>{describePersonal(personal)}</li>;
  return hidden ? <li>Personal data: values are not shown.</li> : null;
}

function DetailChart({ profile, show }: { profile?: ColumnProfile; show: boolean }) {
  if (!show || !profile || isAllUnique(profile)) return null;
  return <Suspense fallback={<Skeleton label="Loading the chart" />}><ColumnDetailChart column={profile} /></Suspense>;
}

function ColumnDetail({ column, profile, dataset, tagged, charts }: { column: string; profile?: ColumnProfile; dataset: Dataset; tagged: TaggedRole[]; charts: boolean }) {
  const hidden = Boolean(profile?.masked) || dataset.schema.piiColumns.includes(column);
  const roles = roleNames(dataset.schema, column, tagged);
  return (
    <div className="column-row-detail">
      <DetailChart profile={profile} show={charts && !hidden} />
      <ul className="plain-list">
        <li className="phone-only">Sample value: {exampleValue(profile, hidden) || 'empty'}</li>
        {roles.length > 0 && <li className="phone-only">Role: {roles.join(', ')}</li>}
        {(profile ? describeColumnFacts(profile) : []).map((f) => <li key={f}>{f}</li>)}
        <PrivacyLine column={column} dataset={dataset} hidden={hidden} />
        {tagged.map((r) => <li key={r.role}>Role {r.role}, tagged by {TAGGED_BY[r.source] ?? r.source} at {percentOf(r.confidence)} confidence.</li>)}
      </ul>
    </div>
  );
}

function ColumnRow({ column, profile, dataset, tagged, meaning, charts }: { column: string; profile?: ColumnProfile; dataset: Dataset; tagged: TaggedRole[]; meaning: string; charts: boolean }) {
  const [open, setOpen] = useState(false);
  return (
    <li>
      <details className="column-row" onToggle={(e) => setOpen(e.currentTarget.open)}>
        <summary>
          <span className="column-row-name" title={column}>{columnName(sourceName(column)) || readableName(sourceName(column))}</span>
          <span className="column-row-meaning">{meaning}</span>
          <span className="chip-row">{roleNames(dataset.schema, column, tagged).map((r) => <Chip key={r} tone="primary">{r}</Chip>)}</span>
          <span className="muted">{`${percent(emptyShare(profile))} empty`}</span>
          <span className="column-row-sample">{exampleValue(profile, dataset.schema.piiColumns.includes(column)) || 'empty'}</span>
        </summary>
        {open && <ColumnDetail column={column} profile={profile} dataset={dataset} tagged={tagged} charts={charts} />}
      </details>
    </li>
  );
}

export function ColumnRows({ dataset, columns, names, meanings }: { dataset: Dataset; columns: ColumnProfile[]; names: string[]; meanings: Map<string, string> }) {
  const roles = (useQuestions(dataset.id).data?.roles ?? []).filter((r) => r.dataset === dataset.id);
  const profile = new Map(columns.map((c) => [c.name, c]));
  const charts = !useDisabledDefaults().some((a) => a.id === 'data-insights');
  return (
    <ul className="plain-list column-rows" aria-label="Columns">
      <li className="column-row-head" aria-hidden="true"><span>Column</span><span>Meaning</span><span>Role</span><span>Empty</span><span>Sample</span></li>
      {names.map((n) => <ColumnRow key={n} column={n} profile={profile.get(n)} dataset={dataset} tagged={roles.filter((r) => r.column === n)} meaning={dataset.schema.meanings[n] || meanings.get(n) || 'No note'} charts={charts} />)}
    </ul>
  );
}
