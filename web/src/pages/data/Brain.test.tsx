import { cleanup, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { countInUse, describeActStep, describeArithmetic, describeArrow, describeBandCaption, describeChance, describeExpected, describeLearned, describeLearning, describeModel, describeRank, describeRuleUse, describeSource, describeSplit, describeRisk, describeVerdict, hintMeasure, hintRisk, isLearning, listMeasures, listUsers, nameLearnButton, roundAbout } from './brainWords';
import { shortTime } from './Brain';
import type { LearnedModel, SuggestedAction } from './homeQueries';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

const MODEL: LearnedModel = { name: 'm', outcome: 'x', entity: 'order', state: 'champion', examples: 100, positives: 10 };
const ACTION: SuggestedAction = { id: 'a', kind: 'campaign', by: 'customers', title: 'A', why: 'w', count: 10, unit: 'people', rank: 1, state: 'suggested', ask: 'review' };

test.each([
  [0.19, 'champion', 'Good enough to use: finds 19% more written reviews than the rule; the bar is 10% more.'],
  [0.029, 'rejected', 'Not used: finds only 2.9% more written reviews than the rule; the bar is 10% more.'],
  [-0.25, 'rejected', 'Not used: finds 25% fewer written reviews than the rule; the bar is 10% more.'],
])('describeVerdict(%s, %s) leads with a plain trust line', (gain, state, words) => {
  expect(describeVerdict({ ...MODEL, state, gainAtTop: gain, outcomeNoun: 'written reviews' })).toBe(words);
});

test('one sample size story: learned from the older split, tested on the newer one', () => {
  const m = { ...MODEL, examples: 98673, ruleExamples: 78938 };
  expect(describeSplit(m)).toBe('Learned from 78,938 orders, tested on 19,735 newer orders.');
  expect(describeSplit(MODEL)).toBeUndefined();
  expect(describeBandCaption(m)).toBe('Outcome rate by rule band, measured on the 78,938 orders CEAP learned from');
  expect(describeBandCaption(MODEL)).toBe('Outcome rate by rule band');
  expect(listMeasures(m).map((r) => r[0])).toEqual(['Learned from', 'Tested on, newer', 'All examples', 'With the outcome']);
  expect(hintMeasure('Calibration error')).toMatch(/at most 0.05 to be used/);
});

test('drivers read as more of a thing makes the outcome more or less likely', () => {
  expect(describeArrow({ feature: 'days_late', label: 'Days late against the promised date', weight: 1, direction: 'up' }).words).toBe('More days late against the promised date \u2192 more likely');
  expect(describeArrow({ feature: 'price', label: 'Order price', weight: 1, direction: 'down' }).words).toBe('More order price \u2192 less likely');
  expect(describeArrow({ feature: 'region_code', label: 'Buyer region', weight: 1, direction: 'down' }).words).toBe('Buyer region \u2192 depends on the value');
  expect(describeArrow({ feature: 'x', label: 'X', weight: 1 }).arrow).toBe('\u2195');
});

const WATCH: SuggestedAction = { ...ACTION, id: 'watch-late-orders', kind: 'check', by: 'source', unit: 'orders', count: 52, chance: 0.5982, expectedValue: 31.1, outcomeUnit: 'bad reviews spotted early', decider: 'rule', model: 'rule: Days to delivery, late first' };
const LOW: LearnedModel = { ...MODEL, name: 'low-score-risk', state: 'rejected', decider: 'rule', ruleLabel: 'Days to delivery, late first', outcome: 'The order gets a 1 or 2 star review', outcomeNoun: 'bad reviews', bands: [{ label: 'delivered in 1 to 4 days', examples: 5, rate: 0.0718 }, { label: 'delivered in 21 to 70 days', examples: 5, rate: 0.1583 }, { label: 'not delivered when reviewed', examples: 5, rate: 0.5982 }] };

test('the Why panel says what happened per outcome, never that CEAP has not learned', () => {
  const writer = { ...MODEL, name: 'review-writer', version: 6, outcomeNoun: 'written reviews' };
  const repurchase = { ...MODEL, name: 'repurchase', state: 'rejected', decider: 'rule', outcomeNoun: 'repeat orders', ruleLabel: 'Most recent buyers first, then most frequent' };
  expect(describeLearning(WATCH, [LOW])).toBe('CEAP tested a model for bad reviews; it did not meet the promotion bar, so this check uses the rule (days to delivery).');
  expect(describeLearning({ ...ACTION, id: 'segment-at_risk', kind: 'program' }, [repurchase])).toBe('CEAP tested a model for repeat orders; it did not meet the promotion bar, so this list uses the rule (most recent buyers first).');
  expect(describeLearning({ ...ACTION, model: 'review-writer@6' }, [writer])).toBe('CEAP tested a model for written reviews; it beat the simple rule, so the model sets the chance.');
  expect(describeLearning({ ...ACTION, kind: 'data_request' }, [])).toBe('Nothing to learn for a data request: ranked by how many records it fixes.');
  expect(describeLearning({ ...ACTION, kind: 'status_columns' }, [])).toMatch(/^Nothing to learn here/);
  expect(describeLearning(ACTION, [])).toMatch(/^CEAP has not learned this kind of action yet/);
  expect(listUsers(LOW, [WATCH, ACTION]).map((a) => a.id)).toEqual(['watch-late-orders']);
  expect(listUsers({ ...MODEL, actionIds: ['a'] }, [ACTION]).map((a) => a.id)).toEqual(['a']);
});

test('expected value shows its arithmetic, and the rank says why', () => {
  const campaign = { ...ACTION, count: 135, holdout: 0.1, chance: 0.4412, expectedValue: 121 * 0.4412, outcomeUnit: 'people who write a review' };
  expect(describeArithmetic(campaign)).toBe('121 people get the ask (135 minus 14 kept as the control group) \u00d7 44.1% = about 53');
  expect(describeArithmetic(WATCH)).toBe('52 orders \u00d7 59.8% = about 31');
  expect(describeArithmetic(ACTION)).toBeUndefined();
  expect(describeRank({ ...campaign, state: 'blocked', blocked: 'No email or phone column yet. A test run without sending still works.' }, 8)).toBe("Rank 8: can't start until there is a contact column; once it can, it would rank by its expected outcomes of 53 people who write a review.");
  expect(describeRank({ ...ACTION, state: 'blocked', blocked: 'Nothing to watch.' }, 3)).toBe("Rank 3: can't start until nothing to watch; once it can, it would rank by its reach of 10 people.");
  expect(describeRank({ ...ACTION, id: 'request-contact' }, 1)).toBe('Rank 1: first, because every campaign waits on it.');
  expect(describeRank({ ...ACTION, state: 'running' }, 7)).toBe('Rank 7: already on.');
  expect(describeRank(WATCH, 2)).toBe('Rank 2: ranked by its expected outcomes of 31 bad reviews spotted early.');
});

test('the act step and the summary line follow real state', () => {
  expect(describeActStep([{ ...ACTION, kind: 'status_columns', state: 'running' }, WATCH])).toEqual({ state: 'done', note: 'Status columns on; 1 check suggested' });
  expect(describeActStep([{ ...ACTION, state: 'running' }])).toEqual({ state: 'done', note: 'A: on' });
  expect(describeActStep([])).toEqual({ state: 'waiting', note: undefined });
  expect(describeLearned(LOW, WATCH)).toBe('Orders not delivered when reviewed: the order gets a 1 or 2 star review 59.8% of the time, against 7.2% to 15.8% for the others. CEAP uses this to watch 52 open orders.');
  expect(describeLearned(LOW)).toMatch(/for the others\.$/);
  const flat = { ...LOW, bands: [{ label: 'a', examples: 10, rate: 0.6 }, { label: 'b', examples: 10, rate: 0.417 }, { label: 'c', examples: 10, rate: 0.417 }] };
  expect(describeLearned(flat)).toContain('against 41.7% for the others.');
  expect(describeLearned(MODEL)).toBeUndefined();
});

test('the contract nouns name what the model and the action count', () => {
  expect(describeExpected({ ...ACTION, expectedValue: 40, outcomeUnit: 'bad reviews prevented' })).toBe('Expected outcomes: about 40 bad reviews prevented');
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
  const lost = { ...MODEL, state: 'rejected', reason: 'AUC 0.729 vs rule 0.665, gap low 0.051, top-10% gain 3%: top-10% gain < 10%', gainAtTop: 0.03, outcomeNoun: 'bad reviews', ruleLabel: 'Days from purchase to delivery, orders not delivered at review time first' };
  expect(describeModel(lost)).toBe('Not used: finds only 3% more bad reviews than the rule; the bar is 10% more.');
  expect(describeModel({ ...MODEL, state: 'rejected' })).toBe('It did not meet the promotion bar, so CEAP keeps the rule.');
  expect(describeModel({ ...MODEL, state: 'rejected', reason: 'AUC 0.6 vs rule 0.5, gap low 0.010, top-10% gain 20%: calibration error 0.080 > 0.05', gainAtTop: 0.2, outcomeNoun: 'reviews' })).toBe('Not used: finds 20% more reviews than the rule, but it did not meet the promotion bar (calibration error 0.080 > 0.05).');
  expect(hintRisk('model')).toMatch(/set by the champion model$/);
  expect(hintRisk('rule')).toBe('Bad-review rate of similar reviewed orders (rule band), not a calibrated chance');
  expect(describeModel({ ...MODEL, state: 'no_labels', reason: 'needs a reviews table' })).toBe('Needs a reviews table.');
  expect(describeRuleUse({ ...lost, decider: 'rule' })).toBe('CEAP uses the simple rule here: Days from purchase to delivery, orders not delivered at review time first.');
  expect(describeRuleUse(MODEL)).toBeUndefined();
  expect(listMeasures({ ...MODEL, decider: 'rule' })).toContainEqual(['Decided by', 'The rule, with band rates']);
  expect(listMeasures({ ...MODEL, decider: 'model' })).toContainEqual(['Decided by', 'The model']);
  expect(describeModel(MODEL)).toBe('CEAP uses it to rank actions.');
  expect(describeModel({ ...MODEL, state: 'no_labels' })).toBe('CEAP needs real outcomes before it can learn this.');
  expect(describeModel({ ...MODEL, state: 'odd' })).toBe('odd');
});

test.each([[42.4, 42], [412, 410], [1234, 1200], [98765, 99000]])('roundAbout(%s) is %s', (n, about) => {
  expect(roundAbout(n)).toBe(about);
});

test('expected value and chance read as plain sentences, and stay empty without a model', () => {
  expect(describeExpected({ ...ACTION, expectedValue: 412 })).toBe('Expected outcomes: about 410 reviews');
  expect(describeExpected({ ...ACTION, ask: undefined, expectedValue: 5 })).toBe('Expected outcomes: about 5 good outcomes');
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
  expect(countInUse({ id: 'd', state: 'ready', models: [{ ...MODEL, use: { state: 'test_only', text: 'x' } }, { ...MODEL, use: { state: 'not_used', text: 'y' } }], loop: [] })).toBeUndefined();
  expect(listUsers({ ...MODEL, actionIds: [] }, [ACTION])).toEqual([]);
  expect(isLearning({ id: 'd', state: 'ready', models: [{ ...MODEL, state: 'training' }], loop: [] })).toBe(true);
  expect(isLearning(undefined)).toBe(false);
  expect(listMeasures(MODEL).map((r) => r[0])).toEqual(['All examples', 'With the outcome']);
  expect(listMeasures({ ...MODEL, examples: 0, auc: 0.7, gainAtTop: -0.1 })).toContainEqual(['AUC, model vs rule', '0.70 vs \u2013']);
  expect(describeRisk(0.3)).toEqual({ label: 'High 30%', tone: 'error' });
  expect(describeRisk(0.15).tone).toBe('warning');
  expect(describeRisk(0.05).tone).toBe('neutral');
});

test('the brain page shows each model in plain words, with drivers, ranked actions and the loop', async () => {
  const { container } = renderApp('/data/olist_orders/brain');
  expect(await screen.findByRole('heading', { level: 1, name: 'What CEAP learned' })).toBeInTheDocument();
  const risk = await screen.findByRole('region', { name: 'The order gets a 1 or 2 star review' });
  expect(risk).toHaveTextContent('In use');
  expect(risk).toHaveTextContent('Good enough to use: finds 80% more outcomes than the rule; the bar is 10% more.');
  const drivers = within(risk).getByRole('list', { name: /What moves/ });
  expect(within(drivers).getAllByRole('listitem')[0]).toHaveTextContent('More days the delivery was late \u2192 more likely');
  expect(await within(risk).findByRole('link', { name: 'Flag reviews written before delivery' })).toHaveAttribute('href', expect.stringMatching(/\/data\/olist_orders\/actions\?why=/));
  expect(within(risk).getByText('How we measured')).toBeInTheDocument();
  expect(risk.querySelector('p.verdict')).not.toHaveTextContent(/AUC/);
  expect(risk.querySelector('p.trust-line')).toHaveTextContent('Trust: passed all label checks; chances are calibrated (calibration error 0.021).');
  expect(within(risk).getByText('Recipe')).toBeInTheDocument();
  expect(screen.getByRole('region', { name: 'The customer buys again within 6 months' }).querySelector('p.trust-line')).toHaveTextContent('Recipe not recorded');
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
  const d = createDemoState().datasets.olist_orders;
  server.use(http.get(`${API}/datasets/olist_orders`, () => HttpResponse.json({ ...d, schema: { ...d.schema, status: 'CONFIRMED' } })));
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
  const cards = await screen.findByRole('group', { name: 'Suggested actions' });
  expect(within(cards).getAllByRole('listitem')[0]).toHaveTextContent('Expected outcomes: about 42 reviews');
  const why = screen.getByRole('region', { name: 'Why this action' });
  expect(why).toHaveTextContent('Expected outcomes: about 42 reviews');
  expect(why).toHaveTextContent(/Rank 1: /);
  expect(why).toHaveTextContent('31% chance per person, from what CEAP learned.');
  expect(within(why).getByRole('list', { name: 'What moves the chance' })).toHaveTextContent('More days since delivery \u2192 less likely');
  await userEvent.click(within(within(cards).getAllByRole('listitem')[1]).getByRole('button', { name: 'Why' }));
  expect(screen.getByRole('region', { name: 'Why this action' })).not.toHaveTextContent('until CEAP has learned');
});

test('the summary shows expected outcomes on learned actions', async () => {
  renderApp('/data/olist_orders');
  const suggested = await screen.findByRole('region', { name: 'Suggested actions' });
  const items = within(suggested).getAllByRole('listitem');
  expect(items.some((li) => li.textContent?.includes('Expected outcomes: about 42 reviews.'))).toBe(true);
});

test('products show a bad review risk chip with a hint, and hide the column without risk', async () => {
  renderApp('/data/olist_orders/products');
  const table = await screen.findByRole('table');
  expect(within(table).getByRole('columnheader', { name: 'Bad review risk' })).toBeInTheDocument();
  expect(within(table).getAllByTitle(/Bad-review rate of similar reviewed orders \(rule band\), not a calibrated chance/).length).toBeGreaterThan(1);
});

test('the products table drops the risk column when no row has risk', async () => {
  server.use(http.get(`${API}/datasets/:id/products`, () => HttpResponse.json({ id: 'olist_orders', state: 'ready', filters: [{ filter: 'all', count: 1 }], total: 1, offset: 0, limit: 25, rows: [{ product: 'p1', units: 1, orders: 1, buyers: 1, reviews: 0, noReviewBuyers: 1, completeness: 1, flags: [] }] })));
  renderApp('/data/olist_orders/products');
  const table = await screen.findByRole('table');
  expect(await within(table).findByText('p1')).toBeInTheDocument();
  expect(within(table).queryByRole('columnheader', { name: 'Bad review risk' })).not.toBeInTheDocument();
});

test('actions group by whether they can start, and a learned card link opens its Why panel', async () => {
  renderApp('/data/online_retail/actions');
  expect(await screen.findByRole('heading', { name: 'Can start now' })).toBeInTheDocument();
  expect(screen.getByRole('heading', { name: 'Waiting on a fix' })).toBeInTheDocument();
  const blocked = within(screen.getByRole('list', { name: 'Waiting on a fix' })).getAllByRole('listitem')[0];
  const title = blocked.querySelector('.action-title')?.textContent ?? '';
  await userEvent.click(within(blocked).getByRole('button', { name: 'Why' }));
  expect(screen.getByRole('region', { name: 'Why this action' })).toHaveTextContent(`Why: ${title}`);
  expect(screen.getByRole('region', { name: 'Why this action' })).toHaveTextContent(/can't start until/);
});

test('a ?why= link opens that action first', async () => {
  renderApp('/data/olist_orders/actions');
  const cards = within(await screen.findByRole('group', { name: 'Suggested actions' })).getAllByRole('listitem');
  const second = cards[1].querySelector('.action-title')?.textContent ?? '';
  const id = (await (await fetch(`${API}/datasets/olist_orders/actions`)).json()).actions.find((a: SuggestedAction) => a.title === second).id;
  cleanup();
  renderApp(`/data/olist_orders/actions?why=${id}`);
  expect(await screen.findByRole('region', { name: 'Why this action' })).toHaveTextContent(`Why: ${second}`);
});

test('an outcome with no trained version shows its label counts, not an empty recipe', async () => {
  const fraud: LearnedModel = { name: 'fraud', outcome: 'The transaction is fraud', entity: 'transaction', state: 'by_app', examples: 5000, positives: 57, reason: 'learned by the Fraud check app' };
  const card: LearnedModel = { name: 'cross-sell', outcome: 'The account gets a first card', entity: 'account', state: 'no_labels', examples: 0, positives: 0, reason: 'needs a card table' };
  server.use(http.get(`${API}/datasets/olist_orders/brain`, () => HttpResponse.json({ id: 'olist_orders', state: 'unavailable', loop: [], models: [fraud, card] })));
  renderApp('/data/olist_orders/brain');
  const region = await screen.findByRole('region', { name: 'The transaction is fraud' });
  expect(region).toHaveTextContent('Labels in this data: 57 of 5,000 transactions have this outcome (1.1%).');
  expect(region.querySelector('p.trust-line')).toBeNull();
  expect(within(region).queryByText('How we measured')).toBeNull();
  expect(within(region).queryByText('Recipe')).toBeNull();
  expect(screen.getByRole('region', { name: 'The account gets a first card' })).toHaveTextContent('Needs more data');
});

test('a champion says what its scores feed, or why no action reads them, with its alert budget', async () => {
  renderApp('/data/olist_orders/brain');
  const line = await screen.findByLabelText('What these scores feed');
  expect(line).toHaveTextContent('No action uses these scores: this data has no person key');
  expect(line).toHaveTextContent('482 alerts: the top 0.5% of 96,478 scored rows, the alert budget of the scoring run.');
});

test('the summary leads with the top business action, its effect and how it is measured, and puts data chores after it', async () => {
  renderApp('/data/olist_orders');
  const suggested = await screen.findByRole('region', { name: 'Suggested actions' });
  const lead = await within(suggested).findByText('Plan cash by the type that moves the most money');
  const items = within(suggested).getAllByRole('listitem');
  expect(items[0]).toContainElement(lead);
  expect(items[0]).toHaveTextContent('Expected effectUnknown until the test reads it.');
  expect(items[0]).toHaveTextContent('Measured byHoldout test.');
  expect(items.slice(1).every((li) => li.textContent?.startsWith('Data chore'))).toBe(true);
});
