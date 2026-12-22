import { Link } from 'react-router-dom';
import { readableName } from '../../lib/words';
import type { Lineage } from './queries';

/** nodeWords names a lineage node the way a page names a table: a raw table id such as shop_orders reads Shop orders. */
function nodeWords(label: string): string {
  return label.replace(/\b[a-z]+(?:_[a-z0-9]+)+\b/g, (id) => readableName(id.replace(/_/g, ' ')));
}

const KIND_WORDS: Record<string, string> = { source: 'Source table', features: 'Features', model: 'Model', action: 'Action' };

export function LineageStrip({ lineage }: { lineage: Lineage }) {
  return (
    <>
      <ol className="lineage" aria-label={`Lineage of ${lineage.model}`}>
        {lineage.nodes.map((n) => (
          <li key={n.id} className={`lineage-node lineage-${n.kind}`}>
            <span className="lineage-kind">{KIND_WORDS[n.kind]}</span>
            <Link to={n.link} title={n.note}>{nodeWords(n.label)}</Link>
            {n.note && n.kind !== 'features' && n.kind !== 'source' && <span className="lineage-note muted">{n.note}</span>}
          </li>
        ))}
      </ol>
      {(lineage.otherUnitSources ?? 0) > 0 && <p className="muted">{lineage.otherUnitSources === 1 ? '1 source' : `${lineage.otherUnitSources} sources`} in another unit.</p>}
      <p className="muted">Each node opens its page. The source tables and features come from how the model's version was made.</p>
    </>
  );
}
