import { render, screen } from '@testing-library/react';
import { sentence } from '../../lib/format';
import { describeGap, describeLeak, describeNotes, SlotTable, type SlotResult } from './SlotTable';

const SQL: SlotResult = { app: 'features-sql', stage: 'features', state: 'passed', champion: true, prAuc: 0.991, defaultPrAuc: 0.949, rulePrAuc: 0.006, gapLow: 0.031, gapHigh: 0.052, leak: { passed: true, compared: 30000, cuts: [600, 650, 700] }, reason: 'it beat the default' };

test('a judged app reads its result, CEAP numbers, its gap over the default and the leak check', () => {
  render(<SlotTable slots={[SQL, { app: 'logistic-model', stage: 'model', state: 'failed' }]} />);
  expect(screen.getByRole('region', { name: /Stage apps judged/ })).toBeTruthy();
  expect(screen.getByText('Champion')).toBeTruthy();
  expect(screen.getByText(/PR-AUC 0.991, default 0.949, rule 0.006. Gap over the default, 95%: \+0.031 to \+0.052/)).toBeTruthy();
  expect(screen.getByText(/Leak check: passed: 30,000 rows at 3 cut times/)).toBeTruthy();
  expect(screen.getByText(/not needed: CEAP keeps the test labels/)).toBeTruthy();
});

test('missing numbers read as a dash and an empty list renders nothing', () => {
  expect(describeGap({ app: 'a', stage: 'features', state: 'running' })).toBe('-');
  expect(describeGap({ app: 'a', stage: 'features', state: 'failed', gapLow: -0.02, gapHigh: 0.01 })).toBe('-0.020 to +0.010');
  expect(describeLeak({ app: 'a', stage: 'features', state: 'leaked', leak: { passed: false } })).toBe('failed');
  const { container } = render(<SlotTable slots={[]} />);
  expect(container.innerHTML).toBe('');
});

test('a probe with no leak check reads its reason as a sentence, with no dash', () => {
  const probe: SlotResult = { app: 'slot-probe', stage: 'features', state: 'error', reason: 'the slot run stopped: the app wrote one row.' };
  expect(describeLeak(probe)).toBeUndefined();
  expect(describeNotes(probe)).toBe('The slot run stopped: the app wrote one row.');
  expect(describeNotes(SQL)).toBe('Leak check: passed: 30,000 rows at 3 cut times. It beat the default.');
  expect(sentence('  ')).toBe('');
});
