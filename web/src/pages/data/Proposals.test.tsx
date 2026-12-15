import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import type { Claim, GoalProposal } from './briefQueries';
import { countClaims, countOpen, describeMode, describeNumbers, describeOutcome } from './proposalWords';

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
  expect(within(reviews).getByRole('link', { name: 'Daily review campaign' })).toHaveAttribute('href', '/data/olist_orders/actions?why=campaign-reviews');
  expect(reviews).toHaveTextContent('run daily');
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
  expect(reviews).toHaveTextContent('Brief and data agree');
  expect(reviews).toHaveTextContent('run weekly');
  expect(reviews).toHaveTextContent('Applied');
  const repeat = screen.getByRole('region', { name: 'More repeat buyers' });
  expect(repeat).toHaveTextContent("CEAP keeps the data's reading");
});

test('accept, edit and reject are stored on the proposal', async () => {
  renderApp('/data/olist_orders/proposals');
  const reviews = await screen.findByRole('region', { name: 'More reviews on products with none' });
  await userEvent.click(within(reviews).getByRole('button', { name: 'Edit' }));
  await userEvent.selectOptions(within(reviews).getByRole('combobox', { name: 'Run campaigns' }), 'weekly');
  await userEvent.click(within(reviews).getByRole('button', { name: 'Save the edit' }));
  expect(await within(reviews).findByText('Edited')).toBeInTheDocument();
  await userEvent.click(within(reviews).getByRole('button', { name: 'Accept' }));
  expect(await within(reviews).findByText('Accepted')).toBeInTheDocument();
  expect(within(reviews).getByText('Decisions (2)')).toBeInTheDocument();
  const bad = screen.getByRole('region', { name: 'Fewer bad reviews' });
  await userEvent.click(within(bad).getByRole('button', { name: 'Reject' }));
  expect((await within(bad).findAllByText('Rejected'))[0]).toBeInTheDocument();
});

test('a failed decision says so, and the summary leads with the top proposal', async () => {
  server.use(http.post(`${API}/datasets/:id/proposals/:goal/decision`, () => HttpResponse.json({ code: 'conflict', message: 'no store', details: [] }, { status: 409 })));
  renderApp('/data/olist_orders/proposals');
  const reviews = await screen.findByRole('region', { name: 'More reviews on products with none' });
  await userEvent.click(within(reviews).getByRole('button', { name: 'Accept' }));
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

test('proposal words', () => {
  const claim: Claim = { id: 'c1', kind: 'definition', text: 't', sentence: 's', columns: [], check: { result: 'confirmed', template: 'rule', detail: 'd', numbers: [{ name: 'rows', value: 1200 }, { name: 'breaking', value: 0 }] } };
  expect(describeNumbers(claim)).toBe('rows: 1,200 \u00b7 breaking: 0');
  expect(describeNumbers({ ...claim, check: { ...claim.check, numbers: [] } })).toBeUndefined();
  expect(countClaims([claim])).toBe('1 statement');
  expect(describeMode('brief')).toMatch(/put your goals first/);
  const p = { outcome: { name: 'g', label: 'The order gets a review', state: 'cannot_learn', reason: 'no order key', examples: 100, positives: 5 } } as GoalProposal;
  expect(describeOutcome(p)).toBe('The order gets a review. CEAP cannot learn this outcome yet (5 of 100 records): no order key.');
  expect(countOpen([])).toBeUndefined();
});
