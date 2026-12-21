import { percent, count } from '../lib/format';
import { describeTrust, listIntervals, listRecipe, type ModelTrust, type Recipe } from './trustWords';

export function TrustLine({ recipe, trust }: { recipe?: Recipe; trust?: ModelTrust }) {
  return <p className="trust-line">{describeTrust(recipe, trust)}</p>;
}

function ValueRows({ rows, label }: { rows: [string, string][]; label: string }) {
  if (rows.length === 0) return null;
  return (
    <ul className="value-list trust-values" aria-label={label}>
      {rows.map(([k, v]) => <li key={k}><span>{k}</span><span>{v}</span></li>)}
    </ul>
  );
}

function ReliabilityTable({ trust }: { trust?: ModelTrust }) {
  const bins = trust?.reliability ?? [];
  if (bins.length === 0) return null;
  return (
    <table className="band-table reliability">
      <caption>Reliability table on the test set, after calibration</caption>
      <thead><tr><th scope="col">Chance</th><th scope="col">Observed</th><th scope="col">Examples</th></tr></thead>
      <tbody>
        {bins.map((b) => <tr key={`${b.predicted}-${b.observed}-${b.examples}`}><td>{percent(b.predicted)}</td><td>{percent(b.observed)}</td><td>{count(b.examples)}</td></tr>)}
      </tbody>
    </table>
  );
}

function SureFold({ recipe, trust }: { recipe?: Recipe; trust?: ModelTrust }) {
  const rows = listIntervals(recipe, trust);
  if (rows.length === 0 && (trust?.reliability ?? []).length === 0) return null;
  return (
    <details className="evidence sure">
      <summary>95% intervals and reliability table</summary>
      <ValueRows rows={rows} label="Intervals" />
      <ReliabilityTable trust={trust} />
    </details>
  );
}

export function TrustDetails({ recipe, trust }: { recipe?: Recipe; trust?: ModelTrust }) {
  return (
    <>
      <SureFold recipe={recipe} trust={trust} />
      <details className="evidence recipe">
        <summary>How this version was made</summary>
        {recipe ? <ValueRows rows={listRecipe(recipe, trust)} label="How this version was made" /> : <p className="muted">Not recorded.</p>}
      </details>
    </>
  );
}
