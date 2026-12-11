import { useQuery } from '@tanstack/react-query';
import { lazy, Suspense } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useApi } from '../api/context';
import { useDatasets } from '../api/queries';
import { readData } from '../api/result';
import { count } from '../lib/format';
import { label, readableName } from '../lib/words';
import { Chip, StatusChip } from '../ui/Chip';
import { Icon } from '../ui/Icon';
import { Banner, Card, ErrorState, PageHeader, Skeleton } from '../ui/Surfaces';
import { TabPanel, Tabs, useTab } from '../ui/Tabs';
import { RelativeTime, ShowMore } from '../ui/Text';
import { DatasetChecks } from './DatasetChecks';
import { DatasetColumns, exampleValue } from './DatasetColumns';
import { DatasetStory } from './DatasetStory';
import { DefaultAppNotes, useDisabledDefaults } from './DefaultAppNotes';
import type { ColumnProfile, Dataset } from './schemaForm';

const TABS = [{ id: 'overview', label: 'Overview' }, { id: 'columns', label: 'Columns' }, { id: 'checks', label: 'Checks' }];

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
        {entityKey.map((c) => <Chip key={`k-${c}`} tone="primary">Key: {c}</Chip>)}
        {timeColumn && <Chip>Time: {timeColumn}</Chip>}
        {piiColumns.map((c) => <Chip key={`p-${c}`} tone="warning">Personal data: {c}</Chip>)}
      </div>
    </Card>
  );
}

const DatasetCharts = lazy(() => import('./DatasetCharts'));

function ColumnCharts({ columns, hidden }: { columns: ColumnProfile[]; hidden: boolean }) {
  if (hidden || columns.length === 0) return null;
  return <Suspense fallback={<Skeleton label="Loading charts" />}><DatasetCharts columns={columns} /></Suspense>;
}

function Overview({ dataset, columns }: { dataset: Dataset; columns: ColumnProfile[] }) {
  const disabled = useDisabledDefaults();
  return (
    <>
      <DefaultAppNotes apps={disabled} />
      {dataset.status === 'FAILED' && <Banner tone="error" icon="error">Loading failed: {dataset.reason ?? 'no reason given'}</Banner>}
      {dataset.status !== 'READY' && dataset.status !== 'FAILED' && <Banner tone="info" icon="schedule">CEAP is still reading this file: {label(dataset.status).toLowerCase()}.</Banner>}
      {dataset.connectors?.map((c) => (
        <Banner key={c.appId} tone={c.lastRun?.status === 'failed' ? 'error' : 'info'} icon="link">
          Updated by {readableName(c.appId)} on a schedule. {c.lastRun ? `Last update ${label(c.lastRun.status).toLowerCase()}.` : 'No update yet.'}
        </Banner>
      ))}
      {dataset.status === 'READY' && <DatasetStory id={dataset.id} enabled />}
      <WhatItIs dataset={dataset} />
      <ColumnCharts columns={columns} hidden={disabled.some((a) => a.id === 'data-insights')} />
      <Card title="Sample values">
        <ul className="plain-list" aria-label="Sample values">
          {columns.map((c) => <li key={c.name}><strong>{c.name}</strong>: {exampleValue(c, dataset.schema.piiColumns.includes(c.name)) || 'empty'} <span className="muted">({count(c.distinctCount)} different values)</span></li>)}
        </ul>
      </Card>
      <Explanation dataset={dataset} />
    </>
  );
}

function useProfile(id: string, ready: boolean) {
  const api = useApi();
  return useQuery({ queryKey: ['profile', id], queryFn: async () => readData(await api.GET('/datasets/{id}/profile', { params: { path: { id } } })), enabled: ready });
}

function Subtitle({ dataset, updatedAt }: { dataset: Dataset; updatedAt?: string }) {
  return <>{count(dataset.rowCount)} rows, {count(dataset.columnCount)} columns{updatedAt && <>, updated <RelativeTime iso={updatedAt} /></>}</>;
}

function TabContent({ tab, dataset, columns }: { tab: string; dataset: Dataset; columns: ColumnProfile[] }) {
  if (tab === 'columns') return <DatasetColumns key={dataset.schema.status} dataset={dataset} columns={columns} />;
  if (tab === 'checks') return <DatasetChecks id={dataset.id} />;
  return <Overview dataset={dataset} columns={columns} />;
}

function DatasetView({ dataset }: { dataset: Dataset }) {
  const [tab, setTab] = useTab(TABS);
  const profile = useProfile(dataset.id, dataset.status === 'READY');
  const summary = useDatasets().data?.items.find((d) => d.id === dataset.id);
  const columns = profile.data?.columns ?? [];
  return (
    <div className="page">
      <Link to="/data" className="back-link"><Icon name="back" size={18} /> Data</Link>
      <PageHeader title={readableName(dataset.id)} subtitle={<Subtitle dataset={dataset} updatedAt={summary?.updatedAt} />}>
        <div className="chip-row"><StatusChip status={dataset.status} /><StatusChip status={dataset.schema.status} /></div>
      </PageHeader>
      <Tabs label="Dataset" tabs={TABS} current={tab} onSelect={setTab} />
      <TabPanel id={tab}>
        {profile.isFetching && <Skeleton />}
        <TabContent tab={tab} dataset={dataset} columns={columns} />
      </TabPanel>
    </div>
  );
}

export function DatasetPage() {
  const { id = '' } = useParams();
  const api = useApi();
  const dataset = useQuery({ queryKey: ['dataset', id], queryFn: async () => readData(await api.GET('/datasets/{id}', { params: { path: { id } } })) });
  if (dataset.isPending) return <div className="page"><Skeleton /></div>;
  if (dataset.isError) return <div className="page"><ErrorState error={dataset.error} onRetry={() => void dataset.refetch()} /></div>;
  return <DatasetView dataset={dataset.data} />;
}
