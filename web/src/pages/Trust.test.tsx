import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TrustDetails, TrustLine } from './Trust';
import { describeTrust, listIntervals, listRecipe, nameBaseline, type ModelTrust, type Recipe } from './trustWords';

const RECIPE: Recipe = {
  path: 'program',
  data: [{ dataset: 'olist', version: 3, snapshot: '5133812957082448255' }],
  features: ['n_events', 'avg_delay_days'],
  label: { definition: 'the final success outcome of a treated action', bias: 'trains only on people CEAP acted on' },
  split: { rule: 'time-based split', cutoff: '2018-09-03T00:00:00Z', train: { rows: 1200, from: '2017-01-01T00:00:00Z', to: '2018-08-01T00:00:00Z' }, test: { rows: 300 } },
  hyperparameters: { max_depth: '4' },
  seed: 7,
  classWeight: { scalePosWeight: 3 },
  rule: { name: 'the champion model' },
  judge: { measure: 'gainAtBudget', minGainAtBudget: 0.02, budget: 20, maxCalibration: 0.05, draws: 1000 },
  code: { gitSha: 'abc1234', xgboost: '2.1.3', python: '3.11.9', numpy: '1.26.4' },
};
const TRUST: ModelTrust = {
  baseRate: 0.25,
  checks: [{ name: 'leak', passed: true, detail: 'ok' }],
  calibrationMethod: 'platt',
  calibrationBefore: 0.12,
  calibrationAfter: 0.02,
  brierBefore: 0.2,
  brierAfter: 0.15,
  reliability: [{ predicted: 0.1, observed: 0.12, examples: 30 }],
  intervals: { auc: { low: 0.61, high: 0.7 }, aucGap: { low: 0.01, high: 0.05 }, gainAtTop: { low: -0.05, high: 0.3 } },
};

test('the trust line comes first and says why a model can or cannot be trusted', () => {
  expect(describeTrust()).toBe('How this version was made is not recorded: it was trained before CEAP kept that record.');
  expect(describeTrust(RECIPE, TRUST)).toBe('Trust: passed all label checks; scores are ranked raw; calibration error after calibration 0.020 (used only to promote).');
  expect(describeTrust({ path: 'brain' }, TRUST)).toBe('Trust: passed all label checks; chances are calibrated (calibration error 0.020).');
  expect(describeTrust({ path: 'brain' }, { ...TRUST, calibrationAfter: 0.09 })).toMatch(/off by 0.090 after calibration/);
  expect(describeTrust(RECIPE, { checks: [{ name: 'negatives', passed: false, detail: '3 in the test set; need 10 in each' }] }))
    .toBe('Not trusted: negatives check failed (3 in the test set; need 10 in each).');
  expect(describeTrust(RECIPE, { checks: [] })).toMatch(/no calibration yet/);
});

test('intervals name the baseline each path compares with', () => {
  expect(nameBaseline(RECIPE)).toBe('the champion model');
  expect(nameBaseline({ path: 'brain' })).toBe('the rule');
  expect(nameBaseline({ path: 'program' })).toBe('the baseline');
  expect(nameBaseline({ path: 'sagemaker' })).toBe('the baseline');
  expect(listIntervals(RECIPE, TRUST)).toEqual([
    ['AUC, 95% interval', '0.61 to 0.70'],
    ['AUC gap over the champion model, 95% interval', '0.010 to 0.050'],
    ['Top-10% gain over the champion model, 95% interval', '-5% to +30%'],
  ]);
  expect(listIntervals(RECIPE)).toEqual([]);
});

test('the recipe lists data, label, split, settings and code', () => {
  const rows = Object.fromEntries(listRecipe(RECIPE, TRUST));
  expect(rows['Data read']).toBe('olist v3 (snapshot 5133812957082448255)');
  expect(rows['Known selection bias']).toMatch(/acted on/);
  expect(rows['Train split']).toBe('1,200 examples, 2017-01-01 to 2018-08-01');
  expect(rows['Test set']).toBe('300 examples');
  expect(rows['Base rate']).toBe('25%');
  expect(rows['Promotion bar']).toMatch(/gain at budget 20 over the champion at least 0.02/);
  expect(rows.Calibration).toBe('platt; calibration error 0.120 \u2192 0.020; Brier score 0.200 \u2192 0.150');
  expect(rows.Code).toMatch(/git abc1234/);
  const brain = Object.fromEntries(listRecipe({ path: 'brain', rule: { name: 'days late', version: 2 }, judge: { measure: 'gainAtTop', minGainAtTop: 0.1, minGapLow: 0 } }));
  expect(brain['Training path']).toBe('The brain');
  expect(Object.fromEntries(listRecipe({ path: 'sagemaker' }))['Training path']).toBe('A program model');
  expect(brain['Rule baseline']).toBe('days late (version 2)');
  expect(brain['Promotion bar']).toMatch(/top-10% gain over the rule at least 10%/);
});

test('the card keeps intervals, the reliability table and the recipe in closed folds', async () => {
  const { container } = render(<><TrustLine recipe={RECIPE} trust={TRUST} /><TrustDetails recipe={RECIPE} trust={TRUST} /></>);
  expect(screen.getByText(/passed all label checks/)).toBeInTheDocument();
  const sure = container.querySelector('details.sure') as HTMLDetailsElement;
  expect(sure.open).toBe(false);
  expect(sure.querySelector('table')).toHaveTextContent('Reliability table on the test set, after calibration');
  await userEvent.click(screen.getByText('95% intervals and reliability table'));
  expect(sure.open).toBe(true);
  expect(screen.getByRole('table', { name: /Reliability table/ })).toBeInTheDocument();
  const fold = screen.getByText('How this version was made');
  await userEvent.click(fold);
  expect(screen.getByRole('list', { name: 'How this version was made' })).toHaveTextContent('scale_pos_weight 3');
});

test('an old version says the recipe was not recorded and does not fail', () => {
  render(<><TrustLine /><TrustDetails /></>);
  expect(screen.getByText(/How this version was made is not recorded/)).toBeInTheDocument();
  expect(screen.getByText('Not recorded.')).toBeInTheDocument();
});
