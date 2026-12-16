import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useDatasets, useProgramList, type DatasetSummary } from '../api/queries';
import { count } from '../lib/format';
import { useUnit } from '../lib/unit';
import { filterTestData } from '../lib/testData';
import { readableName } from '../lib/words';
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
    { key: 'status', header: 'Status', render: (d) => <StatusChip status={d.status} /> },
    { key: 'updated', header: 'Updated', render: (d) => <RelativeTime iso={d.updatedAt} /> },
    { key: 'used', header: 'Used by', render: (d) => (users.get(d.id) ?? []).map(readableName).join(', ') || 'No program yet' },
  ];
}

function DataBody({ items, loaded }: { items: DatasetSummary[]; loaded: boolean }) {
  const programs = useProgramList();
  const shared = useSharedWithMe();
  if (loaded && items.length === 0) return <EmptyState icon="data" title="No data yet" text="Upload a CSV or Parquet file to start." action={<LinkButton to="/data/new">Upload a file</LinkButton>} />;
  if (items.length === 0) return null;
  const list = programs.data?.items ?? [];
  const columns = buildColumns(groupUsers(list), shared);
  return (
    <>
      {groupFamilies(items, list).map((g) => {
        const title = g.main ? `${g.name ?? readableName(g.main)} (${g.members.length} ${g.members.length === 1 ? 'table' : 'tables'})` : 'Other data';
        return (
          <section key={g.main ?? 'other'} className="data-family" aria-label={title}>
            <h2 className="data-family-title">{title}</h2>
            <DataTable caption={title} columns={columns} rows={g.members} rowKey={(d) => d.id} />
          </section>
        );
      })}
    </>
  );
}

export function DataPage() {
  const list = useDatasets(useUnit());
  const [showTest, setShowTest] = useState(false);
  const all = list.data?.items ?? [];
  const items = filterTestData(all, showTest);
  const hidden = all.length - filterTestData(all, false).length;
  return (
    <div className="page">
      <PageHeader title="Data" subtitle="The files CEAP reads. It never changes them; actions go to the places you connect." actions={<LinkButton to="/data/new" icon="upload">Upload a file</LinkButton>} />
      {hidden > 0 && <div className="chip-row"><Chip onClick={() => setShowTest(!showTest)} selected={showTest}>Show test data ({hidden})</Chip></div>}
      {list.isPending && <Skeleton />}
      {list.isError && <ErrorState error={list.error} onRetry={() => void list.refetch()} />}
      <DataBody items={items} loaded={list.isSuccess} />
    </div>
  );
}
