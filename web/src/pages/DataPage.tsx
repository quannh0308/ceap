import { plainWords } from '../lib/plainWords';
import { Link } from 'react-router-dom';
import { useDatasets, useProgramList, type DatasetSummary } from '../api/queries';
import { count } from '../lib/format';
import { useUnit } from '../lib/unit';
import { splitLeftovers } from '../lib/testData';
import { nameCase, readableName } from '../lib/words';
import { LinkButton } from '../ui/Button';
import { Chip, StatusChip } from '../ui/Chip';
import { DataTable, type Column } from '../ui/DataTable';
import { EmptyState, ErrorState, PageHeader, Skeleton } from '../ui/Surfaces';
import { RelativeTime } from '../ui/Text';
import { groupFamilies } from './data/families';
import { sharedWords, useSharedWithMe, type Grant } from '../lib/shared';

export function groupUsers(programs: { id: string; dataset: string }[]): Map<string, string[]> {
  const users = new Map<string, string[]>();
  for (const p of programs) users.set(p.dataset, [...(users.get(p.dataset) ?? []), p.id]);
  return users;
}

/** describeFound names the programs that use a dataset, else what CEAP found in it or its next step. */
export function describeFound(d: DatasetSummary, programs: string[]): string {
  if (programs.length > 0) return `Used by ${programs.map(readableName).join(', ')}`;
  return d.note ? plainWords(d.note) : 'CEAP has not read it yet.';
}

export function linkTable(d: DatasetSummary): string {
  const main = d.family?.id;
  return main && main !== d.id ? `/data/${main}/details/tables?table=${encodeURIComponent(d.id)}` : `/data/${d.id}`;
}

function NameCell({ d, grant }: { d: DatasetSummary; grant?: Grant }) {
  return <><Link to={linkTable(d)}>{readableName(d.id)}</Link>{grant && <span className="muted"> {sharedWords(grant)}</span>}</>;
}

function buildColumns(users: Map<string, string[]>, shared: Map<string, Grant>): Column<DatasetSummary>[] {
  return [
    { key: 'name', header: 'Name', render: (d) => <NameCell d={d} grant={shared.get(d.id)} /> },
    { key: 'rows', header: 'Rows', numeric: true, render: (d) => count(d.rowCount) },
    { key: 'status', header: 'Status', render: (d) => (d.status === 'READY' && d.confirmed === false ? <Chip tone="warning">Needs your check</Chip> : <StatusChip status={d.status} />) },
    { key: 'updated', header: 'Updated', render: (d) => <RelativeTime iso={d.updatedAt} /> },
    { key: 'found', header: 'What CEAP found', render: (d) => describeFound(d, users.get(d.id) ?? []) },
  ];
}

function DataBody({ items, loaded }: { items: DatasetSummary[]; loaded: boolean }) {
  const programs = useProgramList();
  const shared = useSharedWithMe();
  if (loaded && items.length === 0) return <EmptyState icon="data" title="No data yet" text="Upload a CSV or Parquet file to start." action={<LinkButton to="/data/new">Upload a file</LinkButton>} />;
  if (items.length === 0) return null;
  const list = programs.data?.items ?? [];
  const columns = buildColumns(groupUsers(list), shared);
  const { real, leftovers } = splitLeftovers(items);
  return (
    <>
      {groupFamilies(real, list).map((g) => {
        const title = g.main ? `${nameCase(g.name ?? readableName(g.main))} (${g.members.length} ${g.members.length === 1 ? 'table' : 'tables'})` : 'Other data';
        return (
          <section key={g.main ?? 'other'} className="data-family" aria-label={title}>
            <h2 className="data-family-title">{title}</h2>
            <DataTable caption={title} columns={columns} rows={g.members} rowKey={(d) => d.id} />
          </section>
        );
      })}
      {leftovers.length > 0 && (
        <details className="data-family test-data">
          <summary className="data-family-title">Test data ({leftovers.length})</summary>
          <p className="muted">Test and proof loads, and loads that failed or hold no rows.</p>
          <DataTable caption="Test data" columns={columns} rows={leftovers} rowKey={(d) => d.id} />
        </details>
      )}
    </>
  );
}

export function DataPage() {
  const list = useDatasets(useUnit());
  const items = list.data?.items ?? [];
  return (
    <div className="page">
      <PageHeader title="Data" subtitle="The files CEAP reads. It never changes them; actions go to the places you connect." actions={<LinkButton to="/data/new" icon="upload">Add data</LinkButton>} />
      {list.isPending && <Skeleton />}
      {list.isError && <ErrorState error={list.error} onRetry={() => void list.refetch()} />}
      <DataBody items={items} loaded={list.isSuccess} />
    </div>
  );
}
