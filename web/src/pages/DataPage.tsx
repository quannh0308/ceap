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
import { testWork } from './data/writtenBriefWords';
import { sharedWords, useSharedWithMe, type Grant } from '../lib/shared';

export function groupUsers(programs: { id: string; dataset: string }[]): Map<string, string[]> {
  const users = new Map<string, string[]>();
  for (const p of programs) users.set(p.dataset, [...(users.get(p.dataset) ?? []), p.id]);
  return users;
}

/** describeFound is what CEAP found in a dataset or its next step, in owner words, then the programs that use it; a test
 * program a build made is CEAP's own and never named. A copy of another table says so first, by that table's name. */
export function describeFound(d: DatasetSummary, programs: string[] = []): string {
  const found = d.note ? plainWords(d.note) : 'CEAP has not read it yet.';
  const users = programs.filter((p) => !testWork(readableName(p)));
  const line = users.length > 0 ? `${found} Used by ${users.map(readableName).join(', ')}.` : found;
  return d.copyOf ? `A copy of ${readableName(d.copyOf)}. ${line}` : line;
}

/** describeBytes is a table's stored size in words, or a dash while CEAP has not measured it. */
export function describeBytes(bytes?: number): string {
  if (bytes === undefined || bytes <= 0) return '–';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let n = bytes;
  let u = 0;
  while (n >= 1000 && u < units.length - 1) { n /= 1000; u += 1; }
  return `${n >= 100 || u === 0 ? Math.round(n) : n.toFixed(1)} ${units[u]}`;
}

/** sortBySize puts a group's largest tables first, by stored size, else by rows. */
export function sortBySize(rows: DatasetSummary[]): DatasetSummary[] {
  return [...rows].sort((a, b) => (b.bytes ?? 0) - (a.bytes ?? 0) || b.rowCount - a.rowCount || a.id.localeCompare(b.id));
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
    { key: 'size', header: 'Size', numeric: true, render: (d) => describeBytes(d.bytes) },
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
            <DataTable caption={title} columns={columns} rows={sortBySize(g.members)} rowKey={(d) => d.id} />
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
