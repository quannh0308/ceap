import { Link } from 'react-router-dom';
import { programStatus, readSpec, sortRuns, useProgram, useProgramIds, useProgramRuns, type RunSummary } from '../api/queries';
import { useUnit } from '../lib/unit';
import { useProgramTitle } from './programTitle';
import { label, readableName } from '../lib/words';
import { LinkButton } from '../ui/Button';
import { Chip } from '../ui/Chip';
import { Card, EmptyState, ErrorState, PageHeader, Skeleton } from '../ui/Surfaces';
import { RelativeTime } from '../ui/Text';
import { NotRunCard } from './NotRunCard';
import { STATUS_LABELS } from './ProgramPage';

function ProgramItem({ id }: { id: string }) {
  const program = useProgram(id);
  const runs = useProgramRuns(id);
  const title = useProgramTitle(id, readSpec(program.data?.specYaml));
  if (program.isPending || runs.isPending) return <li><Card><Skeleton lines={2} /></Card></li>;
  if (program.isError) return <li><Card><ErrorState error={program.error} /></Card></li>;
  const items = sortRuns(runs.data?.items ?? []);
  const detail = `${readableName(id)}, uses ${readableName(program.data.datasetId)}`;
  if (items.length === 0) return <NotRunCard id={id} title={title} detail={detail} />;
  return <RunProgramCard id={id} title={title} detail={detail} items={items} />;
}

function RunProgramCard({ id, title, detail, items }: { id: string; title: string; detail: string; items: RunSummary[] }) {
  const status = programStatus(items);
  return (
    <li>
      <Link to={`/programs/${id}`} className="card-link">
        <Card>
          <h3>{title}</h3>
          <p className="muted">{detail}</p>
          <div className="chip-row"><Chip tone={status === 'live' ? 'primary' : 'neutral'}>{STATUS_LABELS[status]}</Chip></div>
          <p className="muted">Last {label(items[0].mode).toLowerCase()} <RelativeTime iso={items[0].startedAt} /></p>
        </Card>
      </Link>
    </li>
  );
}

export function ProgramsPage() {
  const { loading, ids } = useProgramIds(useUnit());
  return (
    <div className="page">
      <PageHeader title="Programs" subtitle="Each program finds one kind of missing value and fixes it." actions={<><LinkButton to="/programs/requests" variant="outlined">Requests</LinkButton><LinkButton to="/programs/new" icon="add">New program</LinkButton></>} />
      {loading && <Skeleton />}
      {!loading && ids.length === 0 && <EmptyState title="No program yet" text="Set up a program to find and fix missing values." action={<LinkButton to="/programs/new">New program</LinkButton>} />}
      <ul className="card-grid">{ids.map((id) => <ProgramItem key={id} id={id} />)}</ul>
    </div>
  );
}
