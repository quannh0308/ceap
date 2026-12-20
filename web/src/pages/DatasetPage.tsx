import { useQuery } from '@tanstack/react-query';
import { lazy, Suspense } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { useApi } from '../api/context';
import { useDatasets, useProgramList } from '../api/queries';
import { readData } from '../api/result';
import { count } from '../lib/format';
import { familyName, label, nameCase, readableName } from '../lib/words';
import { Chip, StatusChip } from '../ui/Chip';
import { Banner, Card, ErrorState, Fold, PageHeader, Skeleton } from '../ui/Surfaces';
import { findFamily, groupFamilies } from './data/families';
import { useDataHome } from './data/homeQueries';
import { UsedByPrograms } from './CombinedDatasets';
import { RelativeTime, ShowMore } from '../ui/Text';
import { RowNoun } from './RowNoun';
import { DatasetChecks } from './DatasetChecks';
import { DatasetCosts } from './DatasetCosts';
import { describeDistinct } from './ColumnRows';
import { DatasetColumns, READ_BY_CEAP, exampleValue } from './DatasetColumns';
import { DatasetNeeds } from './DatasetNeeds';
import { DatasetStory, type Insights, useInsights } from './DatasetStory';
import { GroupLinks } from './GroupRoles';
import { DefaultAppNotes, useDisabledDefaults } from './DefaultAppNotes';
import type { ColumnProfile, Dataset } from './schemaForm';

function Explanation({ dataset }: { dataset: Dataset }) {
  const text = dataset.schema.reasons.join(' ');
  if (text === '') return null;
  return <Card title="Why CEAP read it this way"><ShowMore text={text} /></Card>;
}

function describeData(dataset: Dataset): string {
  if (dataset.schema.summary) return dataset.schema.summary;
  const key = dataset.schema.entityKey.join(' and ');
  return `${count(dataset.rowCount)} rows${key ? `, one subject per ${key}` : ''}${dataset.schema.timeColumn ? `, dated by ${dataset.schema.timeColumn}` : ''}.`;
}

function WhatItIs({ dataset }: { dataset: Dataset }) {
  const { entityKey, timeColumn, piiColumns } = dataset.schema;
  return (
    <Card title="What this data is">
      <p>{describeData(dataset)}</p>
      <div className="chip-row" aria-label="Column roles">
        {entityKey.map((c) => <Chip key={`k-${c}`} tone="primary" title="Each record is about one value of this column">One per {readableName(c)}</Chip>)}
        {timeColumn && <Chip title="The column that dates each record">Dated by {readableName(timeColumn)}</Chip>}
        {piiColumns.map((c) => <Chip key={`p-${c}`} tone="warning" title="CEAP never shows these values">Hidden, personal: {readableName(c)}</Chip>)}
      </div>
    </Card>
  );
}

const DatasetCharts = lazy(() => import('./DatasetCharts'));

function ColumnCharts({ columns, hidden }: { columns: ColumnProfile[]; hidden: boolean }) {
  if (hidden || columns.length === 0) return null;
  return <Suspense fallback={<Skeleton label="Loading charts" />}><DatasetCharts columns={columns} /></Suspense>;
}

function ReadyCards({ dataset }: { dataset: Dataset }) {
  const confirmed = dataset.schema.status === 'CONFIRMED';
  return (
    <>
      <DatasetStory id={dataset.id} enabled />
      {confirmed && <Fold title="Links to other tables"><GroupLinks id={dataset.id} /></Fold>}
      {confirmed && <Fold title="What the data is missing"><DatasetNeeds id={dataset.id} /></Fold>}
    </>
  );
}

function ColumnsAtAGlance({ dataset, columns, hidden }: { dataset: Dataset; columns: ColumnProfile[]; hidden: boolean }) {
  return (
    <>
      <WhatItIs dataset={dataset} />
      <ColumnCharts columns={columns} hidden={hidden} />
      <Card title="Sample values">
        <ul className="plain-list" aria-label="Sample values">
          {columns.map((c) => <li key={c.name}><strong>{readableName(c.name)}</strong> <code className="column-code">{c.name}</code>: {exampleValue(c, dataset.schema.piiColumns.includes(c.name)) || 'empty'} <span className="muted">({describeDistinct(c)})</span></li>)}
        </ul>
      </Card>
      <Explanation dataset={dataset} />
    </>
  );
}

function MoreLinks({ table }: { table: string }) {
  const { id = '' } = useParams();
  return <p>More detail: <Link to={`/data/${id}/quality`}>every issue on Quality</Link>, and <Link to={`/data/${id}/details/columns?table=${encodeURIComponent(table)}`}>each column, its charts and sample values in Columns and checks</Link>.</p>;
}

function StatusBanners({ dataset }: { dataset: Dataset }) {
  return (
    <>
      {dataset.status === 'FAILED' && <Banner tone="error" icon="error">Loading failed: {dataset.reason ?? 'no reason given'}</Banner>}
      {dataset.status !== 'READY' && dataset.status !== 'FAILED' && <Banner tone="info" icon="schedule">CEAP is still reading this file: {label(dataset.status).toLowerCase()}.</Banner>}
      {dataset.connectors?.map((c) => (
        <Banner key={c.appId} tone={c.lastRun?.status === 'failed' ? 'error' : 'info'} icon={isMoving(c.lastRun?.status) ? 'schedule' : 'link'}>
          Updated by {readableName(c.appId)} on a schedule. {describeRun(c.lastRun?.status)}
        </Banner>
      ))}
    </>
  );
}

function showsStory(insights: Insights | undefined): boolean {
  return insights !== undefined && (insights.story.about.length > 0 || insights.checksRun > 0 || insights.checksSkipped !== undefined);
}

function Overview({ dataset, columns }: { dataset: Dataset; columns: ColumnProfile[] }) {
  const disabled = useDisabledDefaults();
  const ready = dataset.status === 'READY';
  const glanceHere = !ready || dataset.schema.status !== 'CONFIRMED';
  const insights = useInsights(dataset.id, ready).data;
  const hasStory = showsStory(insights);
  return (
    <>
      <DefaultAppNotes apps={disabled} />
      <StatusBanners dataset={dataset} />
      {ready && <RowNoun table={dataset.id} />}
      {ready && <ReadyCards dataset={dataset} />}
      {!glanceHere && !hasStory && <WhatItIs dataset={dataset} />}
      {glanceHere && <Fold title="Columns at a glance" open={!ready}><ColumnsAtAGlance dataset={dataset} columns={columns} hidden={disabled.some((a) => a.id === 'data-insights')} /></Fold>}
      <MoreLinks table={dataset.id} />
    </>
  );
}

const MOVING_RUNS = new Set(['queued', 'running']);
const MOVING_DATASETS = new Set(['PENDING_UPLOAD', 'LISTING', 'COPYING', 'INGESTING', 'PROFILING']);

function isMoving(status?: string): boolean {
  return status !== undefined && MOVING_RUNS.has(status);
}

function describeRun(status?: string): string {
  if (status === 'queued') return 'An update is waiting to start.';
  if (status === 'running') return 'An update is running now. This page refreshes until it ends.';
  return status ? `Last update ${label(status).toLowerCase()}.` : 'No update yet.';
}

export function pickRefresh(dataset?: Dataset): number | false {
  if (!dataset) return false;
  const moving = MOVING_DATASETS.has(dataset.status) || (dataset.connectors ?? []).some((c) => isMoving(c.lastRun?.status));
  return moving ? 5000 : false;
}

function useProfile(id: string, ready: boolean) {
  const api = useApi();
  return useQuery({ queryKey: ['profile', id], queryFn: async () => readData(await api.GET('/datasets/{id}/profile', { params: { path: { id } } })), enabled: ready });
}

export function runsLine(dataset: Dataset): string {
  if (dataset.kind !== 'append' || !dataset.runs) return '';
  return `version ${dataset.version}, run ${dataset.runs} of ${dataset.runs}, `;
}

function Subtitle({ dataset, updatedAt }: { dataset: Dataset; updatedAt?: string }) {
  return <>{runsLine(dataset)}{count(dataset.rowCount)} rows, {count(dataset.columnCount)} columns{updatedAt && <>, updated <RelativeTime iso={updatedAt} /></>}</>;
}

function JumpLinks() {
  return (
    <nav className="jump-links" aria-label="On this page">
      <span className="muted">On this page:</span> <a href="#columns">Columns</a> <a href="#checks-proposed">Proposed checks</a> <a href="#checks-accepted">Accepted checks</a> <a href="#checks-built-in">Built-in checks</a>
    </nav>
  );
}

function ColumnsTab({ dataset, columns }: { dataset: Dataset; columns: ColumnProfile[] }) {
  return (
    <>
      <JumpLinks />
      <div id="columns"><DatasetColumns key={dataset.schema.status} dataset={dataset} columns={columns} /></div>
      {dataset.schema.reasons.length > 0 && <Fold title="Why CEAP read it this way"><p>{dataset.schema.reasons.join(' ')}</p></Fold>}
    </>
  );
}

type DetailSection = 'tables' | 'columns';

function SectionContent({ section, dataset, columns }: { section: DetailSection; dataset: Dataset; columns: ColumnProfile[] }) {
  if (section === 'columns') return <><ColumnsTab dataset={dataset} columns={columns} /><DatasetChecks id={dataset.id} /></>;
  return <><Overview dataset={dataset} columns={columns} /><Fold title="Programs that use it"><UsedByPrograms datasetId={dataset.id} /></Fold><DatasetCosts dataset={dataset} /></>;
}

function useFamilyName(): string {
  const { id = '' } = useParams();
  return nameCase(useDataHome(id).data?.family.name ?? familyName(id));
}

/** ColumnsChip says whether a person checked the columns, CEAP accepted its own reading, or the reading waits. */
function ColumnsChip({ schema }: { schema: Dataset['schema'] }) {
  if (schema.status !== 'CONFIRMED') return <StatusChip status={schema.status} />;
  if (schema.confirmedBy === READ_BY_CEAP) return <Chip tone="primary" title="CEAP accepted its own reading of the columns; a person can still correct it">Read by CEAP, not yet confirmed</Chip>;
  return <Chip tone="success" title="A person checked how CEAP reads the columns">Columns checked</Chip>;
}

function DatasetView({ dataset, section }: { dataset: Dataset; section: DetailSection }) {
  const name = useFamilyName();
  const profile = useProfile(dataset.id, dataset.status === 'READY');
  const summary = useDatasets().data?.items.find((d) => d.id === dataset.id);
  const columns = profile.data?.columns ?? [];
  return (
    <div className="data-page">
      <PageHeader title={name} subtitle={<Subtitle dataset={dataset} updatedAt={summary?.updatedAt} />}>
        <div className="chip-row"><StatusChip status={dataset.status} /><ColumnsChip schema={dataset.schema} /></div>
      </PageHeader>
      <TablePicker current={dataset.id} section={section} />
      {profile.isFetching && <Skeleton />}
      <SectionContent section={section} dataset={dataset} columns={columns} />
    </div>
  );
}

function TablePicker({ current, section }: { current: string; section: DetailSection }) {
  const { id = '' } = useParams();
  const programs = useProgramList().data?.items ?? [];
  const family = findFamily(groupFamilies(useDatasets().data?.items ?? [], programs), id);
  if (!family || family.members.length < 2) return null;
  return (
    <nav className="chip-row table-picker" aria-label="Tables in this family">
      {family.members.map((m) => (
        <Link key={m.id} to={`/data/${id}/details/${section}?table=${encodeURIComponent(m.id)}`} className={m.id === current ? 'chip chip-primary' : 'chip chip-neutral'} aria-current={m.id === current ? 'page' : undefined}>{readableName(m.id)}</Link>
      ))}
    </nav>
  );
}

export function DatasetPage({ section = 'tables' }: { section?: DetailSection }) {
  const params = useParams();
  const [search] = useSearchParams();
  const id = search.get('table') ?? params.id ?? '';
  const api = useApi();
  const dataset = useQuery({
    queryKey: ['dataset', id],
    queryFn: async () => readData(await api.GET('/datasets/{id}', { params: { path: { id } } })),
    refetchInterval: (query) => pickRefresh(query.state.data),
  });
  if (dataset.isPending) return <Skeleton />;
  if (dataset.isError) return <ErrorState error={dataset.error} onRetry={() => void dataset.refetch()} />;
  return <DatasetView dataset={dataset.data} section={section} />;
}
