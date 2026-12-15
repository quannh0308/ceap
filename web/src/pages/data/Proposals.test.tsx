import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import type { Claim, GoalProposal } from './briefQueries';
import { countClaims, countOpen, describeMode, describeNumbers, describeOutcome, describeShared, startedTitles } from './proposalWords';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

const BRIEF = 'customer_id is one person. We want more reviews on products with none. Ask weekly at most.';

test('data-only mode proposes CEAP\u2019s own goals with what it assumes', async () => {
  const { container } = renderApp('/data/olist_orders/proposals');
  expect(await screen.findByRole('heading', { level: 1, name: 'Proposals' })).toBeInTheDocument();
  expect(screen.getByText(/No brief yet, so CEAP proposes goals from the data alone/)).toBeInTheDocument();
  const reviews = await screen.findByRole('region', { name: 'More reviews on products with none' });
  expect(reviews).toHaveTextContent('Found in the data');
  expect(reviews).toHaveTextContent('What CEAP assumes');
  expect(within(reviews).getByRole('link', { name: 'Review campaign' })).toHaveAttribute('href', '/data/olist_orders/actions?why=campaign-reviews');
  expect(reviews).toHaveTextContent('Review campaign, daily');
  expect(reviews).toHaveTextContent('Runs as a test: no one is contacted until a contact column exists.');
  expect(reviews).toHaveTextContent('Accept starts: Review campaign, daily, 135 people, as a test: no one is contacted until a contact column exists.');
  const nav = screen.getByRole('navigation', { name: 'Data sections' });
  expect(within(nav).getByRole('link', { name: 'Proposals 3 open' })).toHaveAttribute('href', '/data/olist_orders/proposals');
  await expectNoSeriousIssues(container);
});

test('a brief is checked: the wrong statement is contradicted with its numbers and the limit changes the campaign', async () => {
  renderApp('/data/olist_orders/brief');
  expect(await screen.findByRole('heading', { level: 1, name: 'Brief' })).toBeInTheDocument();
  await userEvent.type(screen.getByRole('textbox', { name: 'Brief' }), BRIEF);
  await userEvent.click(screen.getByRole('button', { name: 'Save and check' }));
  const statements = await screen.findByRole('region', { name: 'Statements' });
  expect(statements).toHaveTextContent('3 statements, 1 contradicted by the data');
  const wrong = within(statements).getAllByRole('listitem')[0];
  expect(wrong).toHaveTextContent('Contradicted');
  expect(wrong).toHaveTextContent('99,441 customer_id values belong to 96,096 customer_unique_id values');
  expect(wrong).toHaveTextContent('customer_unique_id: 96,096');
  await userEvent.click(screen.getByRole('link', { name: 'See the proposals' }));
  const reviews = await screen.findByRole('region', { name: 'More reviews on products with none' });
  expect(reviews).toHaveTextContent('Brief and data');
  expect(reviews).toHaveTextContent('Review campaign, weekly');
  expect(reviews).toHaveTextContent('Applied');
  expect(reviews).not.toHaveTextContent('Relies on a contradicted statement');
  const banner = screen.getAllByText(/The data contradicts one statement of your brief/);
  expect(banner).toHaveLength(1);
  const repeat = screen.getByRole('region', { name: 'More repeat buyers' });
  expect(repeat).toHaveTextContent('Relies on a contradicted statement');
  expect(repeat).not.toHaveTextContent('99,441 customer_id');
  const bad = screen.getByRole('region', { name: 'Fewer bad reviews' });
  expect(bad).toHaveTextContent('Does not apply here');
  expect(within(bad).queryByRole('button', { name: 'Edit' })).toBeNull();
  await userEvent.click(within(reviews).getByRole('button', { name: 'Edit' }));
  const daily = within(reviews).getByRole('option', { name: 'daily (breaks your limit "Ask weekly at most.")' });
  expect(daily).toBeDisabled();
});

test('the Brief page calls a limit Applied, the same word as the proposals', async () => {
  renderApp('/data/olist_orders/brief');
  await userEvent.type(await screen.findByRole('textbox', { name: 'Brief' }), BRIEF);
  await userEvent.click(screen.getByRole('button', { name: 'Save and check' }));
  const statements = await screen.findByRole('region', { name: 'Statements' });
  const limit = within(statements).getAllByRole('listitem')[2];
  expect(limit).toHaveTextContent('Applied');
  expect(limit).not.toHaveTextContent('Confirmed');
});

test('accept, edit and reject are stored on the proposal', async () => {
  renderApp('/data/olist_orders/proposals');
  const reviews = await screen.findByRole('region', { name: 'More reviews on products with none' });
  await userEvent.click(within(reviews).getByRole('button', { name: 'Edit' }));
  await userEvent.selectOptions(within(reviews).getByRole('combobox', { name: 'Run the campaign' }), 'weekly');
  await userEvent.click(within(reviews).getByRole('button', { name: 'Save the edit' }));
  expect(await within(reviews).findByText('Edited')).toBeInTheDocument();
  await userEvent.click(within(reviews).getByRole('button', { name: 'Accept' }));
  await userEvent.click(within(reviews).getByRole('button', { name: 'Cancel' }));
  expect(within(reviews).queryByRole('button', { name: 'Yes, accept' })).toBeNull();
  expect(within(reviews).getByText('Edited')).toBeInTheDocument();
  await userEvent.click(within(reviews).getByRole('button', { name: 'Accept' }));
  await userEvent.click(within(reviews).getByRole('button', { name: 'Yes, accept' }));
  expect(await within(reviews).findByText('Accepted')).toBeInTheDocument();
  await userEvent.click(within(reviews).getByText('Decisions (2)'));
  expect(within(reviews).getByText(/started Review campaign/)).toBeInTheDocument();
  const bad = screen.getByRole('region', { name: 'Fewer bad reviews' });
  await userEvent.click(within(bad).getByRole('button', { name: 'Reject' }));
  expect((await within(bad).findAllByText('Rejected'))[0]).toBeInTheDocument();
});

test('a failed decision says so, and the summary leads with the top proposal', async () => {
  server.use(http.post(`${API}/datasets/:id/proposals/:goal/decision`, () => HttpResponse.json({ code: 'conflict', message: 'no store', details: [] }, { status: 409 })));
  renderApp('/data/olist_orders/proposals');
  const reviews = await screen.findByRole('region', { name: 'More reviews on products with none' });
  await userEvent.click(within(reviews).getByRole('button', { name: 'Accept' }));
  await userEvent.click(within(reviews).getByRole('button', { name: 'Yes, accept' }));
  expect(await screen.findByText(/Could not save the decision/)).toBeInTheDocument();
  renderApp('/data/olist_orders');
  const top = await screen.findByRole('region', { name: 'Top proposal' });
  expect(top).toHaveTextContent('More reviews on products with none');
});

test('pages say when there is nothing to propose or the brief could not be read', async () => {
  server.use(http.get(`${API}/datasets/:id/brief`, () => HttpResponse.json({ id: 'x', mode: 'brief', state: 'failed', reason: 'throttled', versions: [{ version: 1, savedAt: '2026-12-15T09:00:00Z', chars: 3 }, { version: 2, savedAt: '2026-12-15T10:00:00Z', chars: 4 }], claims: [], text: 'abcd', version: 2 })));
  renderApp('/data/olist_orders/brief');
  expect(await screen.findByText(/CEAP could not read the brief: throttled/)).toBeInTheDocument();
  expect(screen.getByText('Earlier versions (1)')).toBeInTheDocument();
  renderApp('/data/paysim/proposals');
  expect(await screen.findByText('CEAP has no goal to propose for this data yet.')).toBeInTheDocument();
});

test('a goal with no action disables Accept and says why, and has no Edit', async () => {
  const fraud: GoalProposal = {
    goal: 'catch-is-fraud', title: 'Catch more fraud', source: 'data', state: 'open', outcome: { name: 'catch-is-fraud', label: 'The row has is_fraud = 1', state: 'cannot_learn', reason: 'no order key' },
    saw: [], actions: [], expected: { decider: 'none', text: 'No expected result yet.' }, risks: [], questions: [], limits: [{ text: 'Never contact anyone directly.', setting: 'channel', enforced: false, applies: true, reason: 'CEAP has no setting for this yet' }],
    assumptions: [], decisions: [], accept: { enabled: false, text: 'Nothing to start yet: no order key.' },
  };
  server.use(http.get(`${API}/datasets/:id/proposals`, () => HttpResponse.json({ id: 'paysim', mode: 'brief', state: 'ready', proposals: [fraud] })));
  renderApp('/data/paysim/proposals');
  const card = await screen.findByRole('region', { name: 'Catch more fraud' });
  expect(card).toHaveTextContent('Nothing to start yet: no order key.');
  expect(within(card).getByRole('button', { name: 'Accept' })).toBeDisabled();
  expect(within(card).queryByRole('button', { name: 'Edit' })).toBeNull();
  expect(card).toHaveTextContent('Cannot apply yet');
});

test('proposal words', () => {
  const claim: Claim = { id: 'c1', kind: 'definition', text: 't', sentence: 's', columns: [], check: { result: 'confirmed', template: 'rule', detail: 'd', numbers: [{ name: 'rows', value: 1200 }, { name: 'breaking', value: 0 }] } };
  expect(describeNumbers(claim)).toBe('rows: 1,200 \u00b7 breaking: 0');
  expect(describeNumbers({ ...claim, check: { ...claim.check, numbers: [] } })).toBeUndefined();
  expect(countClaims([claim])).toBe('1 statement');
  expect(describeMode('brief')).toMatch(/put your goals first/);
  const p = { outcome: { name: 'g', label: 'The order gets a review', state: 'cannot_learn', reason: 'no order key', examples: 100, positives: 5 } } as GoalProposal;
  expect(describeOutcome(p)).toBe("The order gets a review. CEAP's models cannot learn this outcome yet (5 positives in 100 examples, base rate 5.0%): no order key.");
  const learned = { outcome: { name: 'g', label: 'Good review', state: 'learned', examples: 99433, positives: 74976, basis: "counted by CEAP's model version 1, trained on 2026-12-15" } } as GoalProposal;
  expect(describeOutcome(learned)).toBe("Good review. CEAP's models learned this outcome (74,976 positives in 99,433 examples, base rate 75.4%, counted by CEAP's model version 1, trained on 2026-12-15).");
  const band = { outcome: { name: 'g', label: 'Any review', state: 'cannot_learn', reason: 'too few negatives to learn from: 98,673 positives in 99,441 examples, base rate 99.2%', examples: 99441, positives: 98673 } } as GoalProposal;
  expect(describeOutcome(band)).toBe("Any review. CEAP's models cannot learn this outcome yet: too few negatives to learn from: 98,673 positives in 99,441 examples, base rate 99.2%.");
  expect(describeShared({ sharedWith: ['More good reviews'] } as GoalProposal)).toBe('The same action also serves "More good reviews". Accepting either starts it once.');
  expect(describeShared({} as GoalProposal)).toBeUndefined();
  expect(startedTitles({ decision: 'accept', at: 'x', started: ['a', 'b'] }, { actions: [{ id: 'a', title: 'Review campaign' }] } as GoalProposal)).toEqual(['Review campaign', 'b']);
  expect(countOpen([])).toBeUndefined();
});

test('an outcome an app learns says so, not that it cannot be learned', () => {
  const p = { outcome: { name: 'g', label: 'catch more fraud', state: 'cannot_learn', reason: "CEAP's own models do not learn fraud; the Fraud check app does, so act on this goal through that app", examples: 5000, positives: 57 } } as GoalProposal;
  expect(describeOutcome(p)).toMatch(/^catch more fraud\. An app learns this outcome, not CEAP's own models \(57 positives in 5,000 examples/);
});
