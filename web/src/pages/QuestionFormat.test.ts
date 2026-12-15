import { buildTopValuesOption } from '../ui/chartOptions';
import { percent } from '../lib/format';
import { formatNumbers, isRateChart, type DataQuestion } from './DatasetQuestions';

const colors = { accent: '#000', muted: '#111', track: '#222', text: '#333', strong: '#444', line: '#555', tooltip: '#666', onTooltip: '#777' };

const fraud = {
  kind: 'relation',
  chart: [{ label: 'CASH_OUT', value: 0.0283 }, { label: 'TRANSFER', value: 0.0267 }, { label: 'CASH_IN', value: 0 }],
} as unknown as DataQuestion;

test('large numbers read with thousands separators, quoted values stay as they are', () => {
  expect(formatNumbers('Which paysim rows have amount up to 1.3733576E7, 205x the average of 67148.00?'))
    .toBe('Which paysim rows have amount up to 13,733,576, 205x the average of 67,148?');
  expect(formatNumbers('The largest oldbalance org is 4904116.14 in 2018.')).toBe('The largest oldbalance org is 4,904,116.14 in 2018.');
  expect(formatNumbers('41.6% of rows have newbalance orig "0.0" and amount "10056.09" (2,080 of 5,000 rows).'))
    .toBe('41.6% of rows have newbalance orig "0.0" and amount "10056.09" (2,080 of 5,000 rows).');
});

test('a chart of rates shows percentages, not zeros', () => {
  expect(isRateChart(fraud)).toBe(true);
  expect(isRateChart({ ...fraud, kind: 'concentration' })).toBe(false);
  expect(isRateChart({ ...fraud, chart: [{ label: 'a', value: 1 }, { label: 'b', value: 0 }] })).toBe(false);
  const values = fraud.chart.map((b) => ({ value: b.label, count: b.value }));
  const series = (buildTopValuesOption(values, colors, percent).series as { label: { formatter: (p: { value: number }) => string } }[])[0];
  expect(series.label.formatter({ value: 0.0283 })).toBe('2.8%');
  const plain = (buildTopValuesOption(values, colors).series as { label: { formatter: (p: { value: number }) => string } }[])[0];
  expect(plain.label.formatter({ value: 2080 })).toBe('2.1K');
});
