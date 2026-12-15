import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { countInUse, describeChance, describeExpected, describeLift, describeLoss, describeModel, describeRuleUse, describeSource, describeRisk, isLearning, listMeasures, nameLearnButton, roundAbout } from './brainWords';
import { shortTime } from './Brain';
import type { LearnedModel, SuggestedAction } from './homeQueries';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

const MODEL: LearnedModel = { name: 'm', outcome: 'x', entity: 'order', state: 'champion', examples: 100, positives: 10 };
const ACTION: SuggestedAction = { id: 'a', kind: 'campaign', by: 'customers', title: 'A', why: 'w', count: 10, unit: 'people', rank: 1, state: 'suggested', ask: 'review' };

test.each([
  [0.8, 'Its top 10% catches 1.8x as many as the simple rule\u2019s top 10%.'],
  [0.02, 'Its top 10% is no better than the simple rule yet.'],
  [-0.2, 'Its top 10% is no better than the simple rule yet.'],
])('describeLift(%s) puts the lift in plain words', (lift, words) => {
  expect(describeLift({ ...MODEL, liftAtTop: lift })).toBe(words);
});

test('the contract nouns name what the model and the action count', () => {
  expect(describeLift({ ...MODEL, liftAtTop: 1.3, outcomeNoun: 'bad reviews' })).toBe('Its top 10% catches 2.3x as many bad reviews as the simple rule\u2019s top 10%.');
  expect(describeExpected({ ...ACTION, expectedValue: 40, outcomeUnit: 'bad reviews prevented' })).toBe('About 40 bad reviews prevented expected');
  expect(listMeasures({ ...MODEL, ruleLabel: 'Days to delivery' })[0]).toEqual(['Simple rule', 'Days to delivery']);
  const brain = { id: 'd', state: 'not_set_up', models: [], loop: [] };
  expect(nameLearnButton(brain, false)).toBe('Start learning');
  expect(nameLearnButton({ ...brain, state: 'ready' }, false)).toBe('Learn again');
  expect(nameLearnButton(brain, true)).toBe('Learning\u2026');
});

test('shortTime keeps bad input as is', () => {
  expect(shortTime('soon')).toBe('soon');
  expect(shortTime('2026-12-10T08:30:00Z')).toMatch(/^Dec 10, /);
});

test('describeModel says why the rule won in plain words, never the raw measures', () => {
  const lost = { ...MODEL, state: 'rejected', reason: 'AUC 0.729 vs rule 0.665, gap low 0.051, lift 0.03: lift < 0.10', liftAtTop: 0.03, outcomeNoun: 'bad reviews', ruleLabel: 'Days from purchase to delivery, orders not delivered at review time first' };
  expect(describeModel(lost)).toBe('Not better enough than the rule (days from purchase to delivery): its top 10% finds 3% more bad reviews; it needs 10%.');
  expect(describeLoss({ ...MODEL, liftAtTop: -0.2 })).toBe('Not better enough than the rule (the simple rule): its top 10% finds 20% fewer outcomes; it needs 10%.');
  expect(describeLoss(MODEL)).toBe('Not better enough than the rule (the simple rule).');
  expect(describeModel({ ...MODEL, state: 'no_labels', reason: 'needs a reviews table' })).toBe('needs a reviews table');
  expect(describeRuleUse({ ...lost, decider: 'rule', ruleExamples: 79000 })).toBe('CEAP uses the rule here: Days from purchase to delivery, orders not delivered at review time first, measured on 79,000 orders.');
  expect(describeRuleUse({ ...MODEL, entity: 'buyer', decider: 'rule', ruleExamples: 5 })).toBe('CEAP uses the rule here: the simple rule, measured on 5 examples.');
  expect(describeRuleUse(MODEL)).toBeUndefined();
  expect(listMeasures({ ...MODEL, decider: 'rule' })).toContainEqual(['Decided by', 'The rule, calibrated by band']);
  expect(listMeasures({ ...MODEL, decider: 'model' })).toContainEqual(['Decided by', 'The model']);
  expect(describeModel(MODEL)).toBe('CEAP uses it to rank actions.');
  expect(describeModel({ ...MODEL, state: 'no_labels' })).toBe('CEAP needs real outcomes before it can learn this.');
  expect(describeModel({ ...MODEL, state: 'odd' })).toBe('odd');
});

test.each([[42.4, 42], [412, 410], [1234, 1200], [98765, 99000]])('roundAbout(%s) is %s', (n, about) => {
  expect(roundAbout(n)).toBe(about);
});

test('expected value and chance read as plain sentences, and stay empty without a model', () => {
  expect(describeExpected({ ...ACTION, expectedValue: 412 })).toBe('About 410 reviews expected');
  expect(describeExpected({ ...ACTION, ask: undefined, expectedValue: 5 })).toBe('About 5 good outcomes expected');
  expect(describeExpected(ACTION)).toBeUndefined();
  expect(describeChance({ ...ACTION, chance: 0.31 })).toBe('31% chance per person');
  expect(describeChance({ ...ACTION, unit: 'orders', chance: 0.31 })).toBe('31% chance each');
  expect(describeSource({ ...ACTION, decider: 'rule', model: 'rule: delivery days' })).toBe('decided by the rule: delivery days');
  expect(describeSource(ACTION)).toBe('from what CEAP learned');
  expect(describeChance(ACTION)).toBeUndefined();
});

test('the brain helpers count models in use, see learning, list measures and grade risk', () => {
  expect(countInUse({ id: 'd', state: 'ready', models: [MODEL, { ...MODEL, state: 'rejected' }], loop: [] })).toBe('1 in use');
  expect(countInUse(undefined)).toBeUndefined();
  expect(isLearning({ id: 'd', state: 'ready', models: [{ ...MODEL, state: 'training' }], loop: [] })).toBe(true);
  expect(isLearning(undefined)).toBe(false);
  expect(listMeasures(MODEL).map((r) => r[0])).toEqual(['Examples', 'With the outcome']);
  expect(listMeasures({ ...MODEL, examples: 0, auc: 0.7, liftAtTop: -0.1 })).toContainEqual(['AUC, model vs rule', '0.70 vs \u2013']);
  expect(describeRisk(0.3)).toEqual({ label: 'High 30%', tone: 'error' });
  expect(describeRisk(0.15).tone).toBe('warning');
  expect(describeRisk(0.05).tone).toBe('neutral');
});

test('the brain page shows each model in plain words, with drivers, ranked actions and the loop', async () => {
  const { container } = renderApp('/data/olist_orders/brain');
  expect(await screen.findByRole('heading', { level: 1, name: 'What CEAP learned' })).toBeInTheDocument();
  const risk = await screen.findByRole('region', { name: 'The order gets a 1 or 2 star review' });
  expect(risk).toHaveTextContent('In use');
  expect(risk).toHaveTextContent('Its top 10% catches 1.8x as many as the simple rule\u2019s top 10%.');
  const drivers = within(risk).getByRole('list', { name: /What moves/ });
  expect(within(drivers).getAllByRole('listitem')[0]).toHaveTextContent('Days the delivery was late, raises the chance');
  expect(await within(risk).findByText('Ranks: Flag reviews written before delivery')).toBeInTheDocument();
  expect(within(risk).getByText('How we measured')).toBeInTheDocument();
  expect(risk.querySelector('p')).not.toHaveTextContent(/AUC/);
  expect(screen.getByRole('region', { name: 'The customer buys again within 6 months' })).toHaveTextContent('Not used');
  expect(screen.getByRole('region', { name: 'The customer answers a CEAP ask' })).toHaveTextContent('CEAP has not sent an ask yet');
  const loop = screen.getByRole('region', { name: 'Learning loop' });
  expect(within(loop).getAllByRole('listitem').map((s) => s.querySelector('strong')?.textContent)).toEqual(['Notice', 'Predict', 'Decide', 'Act', 'Learn']);
  expect(within(loop).getAllByRole('listitem')[3]).toHaveTextContent('Not yet');
  expect(within(screen.getByRole('navigation', { name: 'Data sections' })).getByRole('link', { name: 'What CEAP learned 2 in use' })).toHaveAttribute('href', '/data/olist_orders/brain');
  await expectNoSeriousIssues(container);
});

test('learn again shows progress, then the models in use again', async () => {
  renderApp('/data/olist_orders/brain');
  await userEvent.click(await screen.findByRole('button', { name: 'Learn again' }));
  expect(await screen.findByText('CEAP is learning from the latest outcomes. This takes a few minutes.')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Learning\u2026' })).toBeDisabled();
  expect(screen.getByRole('region', { name: 'The order gets a 1 or 2 star review' })).toHaveTextContent('Learning');
  expect(await screen.findByRole('button', { name: 'Learn again' }, { timeout: 6000 })).toBeEnabled();
  expect(screen.getByRole('region', { name: 'The order gets a 1 or 2 star review' })).toHaveTextContent('In use');
}, 10000);

test('a failed learn start says so', async () => {
  server.use(http.post(`${API}/datasets/:id/brain/learn`, () => HttpResponse.json({ code: 'conflict', message: 'already learning', details: [] }, { status: 409 })));
  renderApp('/data/olist_orders/brain');
  await userEvent.click(await screen.findByRole('button', { name: 'Learn again' }));
  expect(await screen.findByText(/Could not start learning/)).toBeInTheDocument();
});

test('the brain page is calm when the backend is not ready, and says when nothing can be learned', async () => {
  server.use(http.get(`${API}/datasets/:id/brain`, () => HttpResponse.json({ code: 'internal', message: 'boom', details: [] }, { status: 500 })));
  renderApp('/data/olist_orders/brain');
  expect(await screen.findByText('Learning is not ready yet')).toBeInTheDocument();
  expect(screen.getByText('CEAP is still setting up learning for this data. Check back soon.')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Learn again' })).not.toBeInTheDocument();
});

test('data with no outcome to learn from says why and offers no button', async () => {
  renderApp('/data/paysim/brain');
  expect(await screen.findByText('Learning is not ready yet')).toBeInTheDocument();
  expect(screen.getByText(/no outcome CEAP can learn from yet/)).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Learn again' })).not.toBeInTheDocument();
});

test('the Why panel and the cards show the learned chance, or say they rank by reach', async () => {
  renderApp('/data/olist_orders/actions');
  const cards = await screen.findByRole('list', { name: 'Suggested actions' });
  expect(within(cards).getAllByRole('listitem')[0]).toHaveTextContent('About 42 reviews expected');
  const why = screen.getByRole('region', { name: 'Why this action' });
  expect(why).toHaveTextContent('About 42 reviews expected');
  expect(why).toHaveTextContent('31% chance per person, from what CEAP learned.');
  expect(within(why).getByRole('list', { name: 'What moves the chance' })).toHaveTextContent('Days since delivery, lowers the chance');
  await userEvent.click(within(within(cards).getAllByRole('listitem')[1]).getByRole('button', { name: 'Why' }));
  expect(screen.getByRole('region', { name: 'Why this action' })).toHaveTextContent('Ranked by reach until CEAP has learned this.');
});

test('the summary shows expected outcomes on learned actions', async () => {
  renderApp('/data/olist_orders');
  const suggested = await screen.findByRole('region', { name: 'Suggested actions' });
  expect(within(suggested).getAllByRole('listitem')[0]).toHaveTextContent('About 42 reviews expected.');
});

test('products show a bad review risk chip with a hint, and hide the column without risk', async () => {
  renderApp('/data/olist_orders/products');
  const table = await screen.findByRole('table');
  expect(within(table).getByRole('columnheader', { name: 'Bad review risk' })).toBeInTheDocument();
  expect(within(table).getAllByTitle(/Chance of a 1 or 2 star review/).length).toBeGreaterThan(1);
});

test('the products table drops the risk column when no row has risk', async () => {
  server.use(http.get(`${API}/datasets/:id/products`, () => HttpResponse.json({ id: 'olist_orders', state: 'ready', filters: [{ filter: 'all', count: 1 }], total: 1, offset: 0, limit: 25, rows: [{ product: 'p1', units: 1, orders: 1, buyers: 1, reviews: 0, noReviewBuyers: 1, completeness: 1, flags: [] }] })));
  renderApp('/data/olist_orders/products');
  const table = await screen.findByRole('table');
  expect(await within(table).findByText('p1')).toBeInTheDocument();
  expect(within(table).queryByRole('columnheader', { name: 'Bad review risk' })).not.toBeInTheDocument();
});
