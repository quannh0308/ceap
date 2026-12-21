import { Link } from 'react-router-dom';
import type { Lineage } from './queries';

const KIND_WORDS: Record<string, string> = { source: 'Source table', features: 'Features', model: 'Model', action: 'Action' };

export function LineageStrip({ lineage }: { lineage: Lineage }) {
  return (
    <>
      <ol className="lineage" aria-label={`Lineage of ${lineage.model}`}>
        {lineage.nodes.map((n) => (
          <li key={n.id} className={`lineage-node lineage-${n.kind}`}>
            <span className="lineage-kind">{KIND_WORDS[n.kind]}</span>
            <Link to={n.link} title={n.note}>{n.label}</Link>
            {n.note && n.kind !== 'features' && n.kind !== 'source' && <span className="lineage-note muted">{n.note}</span>}
          </li>
        ))}
      </ol>
      {(lineage.otherUnitSources ?? 0) > 0 && <p className="muted">{lineage.otherUnitSources === 1 ? '1 source' : `${lineage.otherUnitSources} sources`} in another unit.</p>}
      <p className="muted">Each node opens its page. The source tables and features come from how the model's version was made.</p>
    </>
  );
}
