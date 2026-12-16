import { label } from '../lib/words';
import { Fold } from '../ui/Surfaces';
import type { Dataset } from './schemaForm';

function usd(value: number): string {
  return value < 0.01 ? 'under 0.01 USD' : `${value.toFixed(2)} USD`;
}

export function DatasetCosts({ dataset }: { dataset: Dataset }) {
  const costs = dataset.costs ?? [];
  const refusal = dataset.refusal;
  if (costs.length === 0 && !refusal) return null;
  return (
    <Fold title="Data job cost">
      {refusal && (
        <p>
          {`${label(refusal.step)} did not start: ${refusal.unitName} has ${usd(refusal.usedUsd)} of its ${usd(refusal.limitUsd)} data jobs budget used this month, and the job may cost ${usd(refusal.estimateUsd)}.`}
        </p>
      )}
      {costs.length > 0 && (
        <table aria-label="Cost of each data job of this version">
          <thead><tr><th scope="col">Step</th><th scope="col">Held before it started</th><th scope="col">Spent</th></tr></thead>
          <tbody>
            {costs.map((c) => (
              <tr key={c.step}><td>{label(c.step)}</td><td>{usd(c.estimateUsd)}</td><td>{c.actualUsd === undefined ? 'still running' : usd(c.actualUsd)}</td></tr>
            ))}
          </tbody>
        </table>
      )}
    </Fold>
  );
}
