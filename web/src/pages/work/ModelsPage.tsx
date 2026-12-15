import { Link } from 'react-router-dom';
import { readSpec, useProgramIds, usePrograms } from '../../api/queries';
import { Chip } from '../../ui/Chip';
import { Card, EmptyState, ErrorState, PageHeader, Skeleton } from '../../ui/Surfaces';
import { ModelCard } from '../ModelCard';
import { useSearch } from './queries';

const STATE_WORDS: Record<string, string> = { champion: 'In use', rejected: 'Did not beat the rule', failed_checks: 'Failed a label check', no_labels: 'Needs more data' };

function LearnedModels() {
  const found = useSearch('@');
  if (found.isPending) return <Skeleton label="Listing the learned models" />;
  if (found.isError) return <ErrorState error={found.error} onRetry={() => void found.refetch()} />;
  const models = found.data.items.filter((h) => h.kind === 'model');
  if (models.length === 0) return <EmptyState title="No learned models yet" text="Open a dataset and press Learn on What CEAP learned." />;
  return (
    <ul className="list-items">
      {models.map((m) => {
        const [state, family] = (m.note ?? '').split(' on ');
        return (
          <li key={m.id}>
            <Link to={m.to} className="list-item">
              <span className="list-item-text"><strong>{m.label}</strong> <span className="muted">on {family}</span></span>
              <Chip tone={state === 'champion' ? 'success' : 'neutral'}>{STATE_WORDS[state.replace(' ', '_')] ?? state}</Chip>
            </Link>
          </li>
        );
      })}
    </ul>
  );
}

function ProgramModels() {
  const { loading, ids } = useProgramIds();
  const programs = usePrograms(ids);
  if (loading || programs.some((p) => p.isPending)) return <Skeleton />;
  const models = programs.flatMap((p) => {
    const spec = readSpec(p.data?.specYaml);
    return p.data && spec.rank?.model ? [{ name: spec.rank.model, programId: p.data.id, metric: spec.success ?? '', datasetId: p.data.datasetId }] : [];
  });
  if (models.length === 0) return <EmptyState title="No program models yet" text="A program can rank its records with a model. None does yet." />;
  return <>{models.map((m) => <ModelCard key={m.name} {...m} />)}</>;
}

export function ModelsPage() {
  return (
    <div className="page">
      <PageHeader title="Models" subtitle="Every model CEAP uses: the ones it learned from your data's own outcomes, and the ones that rank a program's records." />
      <Card title="Learned from your data"><LearnedModels /></Card>
      <Card title="Program models"><ProgramModels /></Card>
    </div>
  );
}
