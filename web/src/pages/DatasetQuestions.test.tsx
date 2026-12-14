import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { screen, within } from '@testing-library/react';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { nameKind, openNext } from './DatasetQuestions';

useMockServer();
beforeEach(() => {
  localStorage.clear();
  server.use(...buildDemoHandlers(API, createDemoState()));
});

test('the overview shows questions mined from the data, with the SQL behind them', async () => {
  const { container } = renderApp('/data/online_retail_full');
  const card = (await screen.findByRole('heading', { name: 'Questions CEAP asked about this data' })).closest('section') as HTMLElement;
  expect(await within(card).findByText(/United Kingdom/, { selector: 'h3' })).toBeInTheDocument();
  expect(within(card).getByText(/It read online_retail_full v\d+ and ran 1 queries/)).toBeInTheDocument();
  expect(within(card).getAllByText('SQL behind this answer').length).toBeGreaterThan(0);
  await expectNoSeriousIssues(container);
});

test('while CEAP mines again the card says so', async () => {
  server.use(http.get(`${API}/datasets/:id/questions`, ({ params }) =>
    HttpResponse.json({ id: params.id, status: 'mining', probes: 0, reads: [], questions: [] })));
  renderApp('/data/online_retail_full');
  expect(await screen.findByText(/CEAP is mining this data again/)).toBeInTheDocument();
  expect(screen.queryByText(/No fact stood out/)).not.toBeInTheDocument();
});

test('a question opens a prefilled program, check or data request', async () => {
  renderApp('/data/online_retail_full');
  const card = (await screen.findByRole('heading', { name: 'Questions CEAP asked about this data' })).closest('section') as HTMLElement;
  const buttons = await within(card).findAllByRole('button', { name: /Start a program|Review the checks|Ask the owner/ });
  expect(buttons.length).toBeGreaterThan(0);
  const start = within(card).getAllByRole('button', { name: /Start a program/ })[0];
  await userEvent.click(start);
  expect(JSON.parse(localStorage.getItem('ceap.draft') ?? '{}')).toMatchObject({ step: 1, datasetId: 'online_retail_full' });
});

test('openNext sends a check to the checks tab', () => {
  const to: string[] = [];
  openNext('olist', { kind: 'check', label: 'x', rule: 'a >= b' }, (t) => to.push(t));
  expect(to).toEqual(['/data/olist?tab=checks']);
  openNext('olist', { kind: 'request', label: 'y' }, (t) => to.push(t));
  expect(to).toHaveLength(1);
});

test('openNext starts a prefilled program at the review step', () => {
  const to: string[] = [];
  openNext('olist', { kind: 'program', label: 'z', template: 'review-request', spec: 'program: x', gaps: 'SELECT 1' }, (t) => to.push(t));
  expect(to).toEqual(['/programs/new']);
  expect(JSON.parse(localStorage.getItem('ceap.draft') ?? '{}')).toMatchObject({ step: 2, specYaml: 'program: x', gapsSql: 'SELECT 1' });
});

test('a worded question leads and keeps the mined sentence under it', async () => {
  server.use(http.get(`${API}/datasets/online_retail_full/questions`, () => HttpResponse.json({ datasetId: 'olist', status: 'ready', probes: 1, reads: [], questions: [
    { kind: 'relation', dataset: 'olist', columns: ['a'], question: 'Mined question?', worded: 'Plain question?', finding: 'f', score: 1, support: 1, sql: 'SELECT 1', action: 'explain', chart: [], next: { kind: 'check', label: 'Check' } },
  ] })));
  renderApp('/data/online_retail_full');
  expect(await screen.findByRole('heading', { name: 'Plain question?' })).toBeInTheDocument();
  expect(screen.getByText('Mined as: Mined question?')).toBeInTheDocument();
});

test('fact kinds have plain names', () => {
  expect(nameKind('skew')).toBe('Few hold most');
  expect(nameKind('new_kind')).toBe('new_kind');
});
