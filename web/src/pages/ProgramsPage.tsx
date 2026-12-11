import { Link } from 'react-router-dom';
import { programStatus, readSpec, sortRuns, useProgram, useProgramIds, useProgramRuns } from '../api/queries';
import { goalTitle } from '../lib/sentences';
import { label, readableName } from '../lib/words';
import { LinkButton } from '../ui/Button';
import { Chip } from '../ui/Chip';
import { Card, EmptyState, ErrorState, PageHeader, Skeleton } from '../ui/Surfaces';
import { RelativeTime } from '../ui/Text';
import { STATUS_LABELS } from './ProgramPage';

function ProgramItem({ id }: { id: string }) {
  const program = useProgram(id);
  const runs = useProgramRuns(id);
  if (program.isPending) return <li><Card><Skeleton lines={2} /></Card></li>;
  if (program.isError) return <li><Card><ErrorState error={program.error} /></Card></li>;
  const items = sortRuns(runs.data?.items ?? []);
  const status = programStatus(items);
  const title = goalTitle(readSpec(program.data.specYaml));
  return (
    <li>
      <Link to={`/programs/${id}`} className="card-link" aria-label={`${title}, ${readableName(id)}`}>
        <Card>
          <h3>{title}</h3>
          <p className="muted">{readableName(id)}, uses {readableName(program.data.datasetId)}</p>
          <div className="chip-row"><Chip tone={status === 'live' ? 'primary' : 'neutral'}>{STATUS_LABELS[status]}</Chip></div>
          {items[0] && <p className="muted">Last {label(items[0].mode).toLowerCase()} <RelativeTime iso={items[0].startedAt} /></p>}
        </Card>
      </Link>
    </li>
  );
}

export function ProgramsPage() {
  const { loading, ids } = useProgramIds();
  return (
    <div className="page">
      <PageHeader title="Programs" subtitle="Each program finds one kind of missing value and fixes it." actions={<LinkButton to="/programs/new" icon="add">New program</LinkButton>} />
      {loading && <Skeleton />}
      {!loading && ids.length === 0 && <EmptyState title="No program yet" text="Set up a program to find and fix missing values." action={<LinkButton to="/programs/new">New program</LinkButton>} />}
      <ul className="card-grid">{ids.map((id) => <ProgramItem key={id} id={id} />)}</ul>
    </div>
  );
}
