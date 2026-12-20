import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { compareRows, describeCalibration, describeCost, describeGate, describeScores, describeShare, describeShift, type OutcomeCard } from './outcomeWords';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

const CARD: OutcomeCard = {
  state: 'passed', mode: 'first', passed: true, rare: true, budget: 0.005, baseRate: 0.0042,
  predicts: 'the card payment is fraud', rule: 'rank average of amount against the card\'s 90-day mean', prAuc: 0.62, rulePrAuc: 0.11,
  prAucGapLow: 0.45, prAucGapHigh: 0.55, recall: 0.41, ruleRecall: 0.08, recallGapLow: 0.3, recallGapHigh: 0.36, calibration: 0.0004,
  windows: [{ window: 'train', positives: 63000, negatives: 14900000, to: '2016-01-01T00:00:00Z' }, { window: 'test', positives: 21000, negatives: 4970000, from: '2018-01-01T00:00:00Z' }],
  leakage: ['scenario'], suspected: [{ feature: 'r_errors', auc: 0.991 }], costUsd: 0.21, estimateUsd: 0.41, capUsd: 0.5, accepted: false,
};

test('the card words name the gate, the bounds and the cost', () => {
  expect(compareRows(CARD)[0]).toEqual(['PR-AUC', '0.620', '0.110', '0.450 to 0.550']);
  expect(compareRows(CARD)[1][0]).toBe('Recall in the top 0.5%');
  expect(describeGate(CARD)).toMatch(/^Passed: the model beat the rule on PR-AUC/);
  expect(describeGate({ ...CARD, passed: false, failed: ['the recall gap\'s lower bound is not above 0'] })).toMatch(/^Did not pass.*recall gap/);
  expect(describeCost(CARD)).toBe('Cost $0.21, reserved $0.41, cap $0.50.');
  expect(describeShare(CARD.windows![0])).toBe('0.42%');
  expect(describeScores({ ...CARD, scores: { scored: 24937300, alerts: 124687, dataVersion: 2, drift: 'healthy' } })).toBe('Scored 24,937,300 rows of version 2; 124,687 carry the alert flag. Drift on this version: healthy.');
  expect(compareRows({ state: 'running', mode: 'first' })).toEqual([]);
  expect(describeCalibration({ ...CARD, calibration: 0.00218, baseRate: 0.0036545 })).toBe('Calibration error 0.00218 against a base rate of 0.365% and a bar of 0.00073 (a fifth of it).');
  const shifted = [{ window: 'calibration', positives: 24248, negatives: 4963670 }, { window: 'test', positives: 18227, negatives: 4969312 }];
  expect(describeShift({ ...CARD, windows: shifted })).toBe('The outcome\'s share moved from 0.486% in the calibration window to 0.365% in the test window, so chances set on the calibration window miss the test window.');
  expect(describeShift(CARD)).toBeUndefined();
});

test('a suggested outcome shows its first model card and Accept starts the action', async () => {
  let accepted = '';
  server.use(
    http.get(`${API}/datasets/:id/brain`, () => HttpResponse.json({ id: 'olist_orders', state: 'not_set_up', loop: [], models: [
      { name: 'label-card_history-is_fraud', outcome: 'Learn which card payments are fraud', entity: 'card payment', state: 'suggested', examples: 24937300, positives: 105740, card: CARD }] })),
    http.post(`${API}/datasets/:id/actions/:actionId/start`, ({ params }) => {
      accepted = String(params.actionId);
      return HttpResponse.json({ id: accepted, kind: 'outcome', by: 'ceap', title: 'Learn', why: 'w', count: 1, unit: 'card payments', rank: 1, state: 'running' });
    }),
  );
  renderApp('/data/olist_orders/brain');
  const card = await screen.findByRole('region', { name: 'Model card: Learn which card payments are fraud' });
  expect(within(card).getByText(/A capped first model CEAP trained by itself/)).toBeInTheDocument();
  expect(within(card).getByRole('table', { name: 'Model against the rule, on the full test window' })).toBeInTheDocument();
  expect(within(card).getByText('Test (never sampled)')).toBeInTheDocument();
  await userEvent.click(within(card).getByRole('button', { name: 'Accept and use this model' }));
  await vi.waitFor(() => expect(accepted).toBe('learn-card_history-is_fraud'));
});

test('a refused first model disables Accept with its reason', async () => {
  server.use(http.get(`${API}/datasets/:id/brain`, () => HttpResponse.json({ id: 'olist_orders', state: 'not_set_up', loop: [], models: [
    { name: 'label-t-y', outcome: 'Learn which rows are churned', entity: 'row', state: 'suggested', examples: 1000, positives: 40,
      card: { state: 'refused', mode: 'first', reason: 'the train window has 30 positives and 600 negatives; it needs 500 of each', acceptBlocked: 'the train window has 30 positives and 600 negatives; it needs 500 of each' } }] })));
  renderApp('/data/olist_orders/brain');
  const button = await screen.findByRole('button', { name: 'Accept and learn' });
  expect(button).toBeDisabled();
  expect(screen.getAllByText(/it needs 500 of each/).length).toBeGreaterThan(0);
});

test('a derived label counts its rows, drops drivers from its own definition and names the champion app', async () => {
  const card: OutcomeCard = { ...CARD, mode: 'full', accepted: true, predicts: 'tip_amount >= 0.2 * fare_amount', population: 'payment_type = 1', championApp: 'features-sql',
    drivers: [{ feature: 'r_fare_amount', label: 'fare_amount', weight: 0.6, direction: 'down', fromLabel: true }, { feature: 'c_store_and_fwd_flag', label: 'x', weight: 0.2, direction: 'up' }] };
  server.use(http.get(`${API}/datasets/:id/brain`, () => HttpResponse.json({ id: 'olist_orders', state: 'not_set_up', loop: [], models: [
    { name: 'tip', outcome: 'Tip of 20%', entity: 'taxi ride', state: 'champion', examples: 525461703, positives: 349407099, card }] })));
  renderApp('/data/olist_orders/brain');
  const region = await screen.findByRole('region', { name: 'Model card: Tip of 20%' });
  expect(screen.getByText('Labels in this data: 349,407,099 of 525,461,703 examples on the rows where the rider paid by card have this outcome (66.5%).')).toBeInTheDocument();
  expect(within(region).getByText(/learned on the features of the features-sql app/)).toBeInTheDocument();
  expect(within(region).getByText(/Left out of what moves it: fare_amount\. The outcome is defined from it/)).toBeInTheDocument();
  const bars = within(region).getByRole('list', { name: 'What moves the model: Tip of 20%' });
  expect(bars).toHaveTextContent('A more common store_and_fwd_flag value');
  expect(bars).not.toHaveTextContent('fare_amount');
});

test('the predicts line names the population once', async () => {
  const { describePredicts } = await import('./outcomeWords');
  expect(describePredicts({ state: 'passed', mode: 'full', predicts: 'tip_amount >= 0.2 * fare_amount on the rows where payment_type = 1', population: 'payment_type = 1' }))
    .toBe('Predicts: a tip of at least 20% of the fare on the rows where the rider paid by card. The gated run after Accept.');
  expect(describePredicts({ state: 'passed', mode: 'full', predicts: 'a tip', population: 'payment_type = 1' })).toBe('Predicts: a tip (rows where the rider paid by card). The gated run after Accept.');
});
