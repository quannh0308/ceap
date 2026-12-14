import { Link } from 'react-router-dom';
import { useProgramList } from '../api/queries';
import { readableName } from '../lib/words';
import { Card } from '../ui/Surfaces';

export function CombinedDatasets({ datasetId, joins }: { datasetId: string; joins?: Record<string, string> }) {
  const names = Object.keys(joins ?? {}).sort();
  if (!joins || names.length === 0) return null;
  return (
    <Card title="Datasets this program combines">
      <p className="muted">The gap SQL reads the main dataset as {'{{dataset}}'} and each joined one as {'{{dataset:<name>}}'}. Every run records the version of each one it read.</p>
      <ul className="plain-list" aria-label="Combined datasets">
        <li><Link to={`/data/${datasetId}`}>{readableName(datasetId)}</Link> <span className="muted">(main dataset)</span></li>
        {names.map((n) => <li key={n}><Link to={`/data/${joins[n]}`}>{readableName(joins[n])}</Link> <span className="muted">(joined as {n})</span></li>)}
      </ul>
    </Card>
  );
}

export function describeUse(datasetId: string, program: { dataset: string; joins?: Record<string, string> }): string {
  if (program.dataset === datasetId) return 'main dataset';
  const name = Object.keys(program.joins ?? {}).find((n) => program.joins?.[n] === datasetId);
  return name ? `joined as ${name}` : '';
}

export function UsedByPrograms({ datasetId }: { datasetId: string }) {
  const items = (useProgramList().data?.items ?? []).filter((p) => describeUse(datasetId, p) !== '');
  if (items.length === 0) return null;
  return (
    <Card title="Used by programs">
      <ul className="plain-list" aria-label="Programs that read this dataset">
        {items.map((p) => <li key={p.id}><Link to={`/programs/${p.id}`}>{readableName(p.id)}</Link> <span className="muted">({describeUse(datasetId, p)})</span></li>)}
      </ul>
    </Card>
  );
}
