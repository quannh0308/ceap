import { render, screen, within } from '@testing-library/react';
import { DatasetCosts } from './DatasetCosts';
import type { Dataset } from './schemaForm';

const base = { id: 'gate_care', version: 1, status: 'READY', table: 't', rowCount: 10, columnCount: 2, reason: null, schema: { status: 'NONE' } } as unknown as Dataset;

test('a version shows what each data job held before it started and what it spent', () => {
  render(<DatasetCosts dataset={{ ...base, costs: [{ step: 'ingest', estimateUsd: 0.44, actualUsd: 0.031533 }, { step: 'profile', estimateUsd: 0.44 }] }} />);
  const rows = within(screen.getByRole('table', { name: 'Cost of each data job of this version' })).getAllByRole('row');
  expect(rows[1]).toHaveTextContent('Ingest0.44 USD0.03 USD');
  expect(rows[2]).toHaveTextContent('Profile0.44 USDstill running');
});

test('a refused job names the unit, its limit, the spend and the estimate', () => {
  const refusal = { step: 'ingest', unit: 'u_fraud', unitName: 'Fraud', limitUsd: 0.3, usedUsd: 0.001, estimateUsd: 0.44, message: 'm' };
  render(<DatasetCosts dataset={{ ...base, refusal }} />);
  expect(screen.getByText(/did not start: Fraud has under 0.01 USD of its 0.30 USD data jobs budget used this month, and the job may cost 0.44 USD/)).toBeInTheDocument();
});

test('a version with no gated job shows nothing', () => {
  const { container } = render(<DatasetCosts dataset={base} />);
  expect(container).toBeEmptyDOMElement();
});
