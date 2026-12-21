import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { seedDemoRuns } from '../demo/runs';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { findAppItems, findConnectionItems, findRunItems, findStaleRequestItems } from './Attention';
import { greet, hoursToNextUpdate } from './HomePage';
import { groupChores } from './work/HomeViews';
import { splitHomeReads } from './work/homeReads';

useMockServer();

test('home shows what needs you, then a card per program with its result', async () => {
  const state = seedDemoRuns(createDemoState());
  state.programs = { 'catalog-fill': state.programs['catalog-fill'], 'review-request': state.programs['review-request'] };
  state.actions['review-request'] = { ask: { channels: { webhook: { enabled: false, reason: 'timeout', secretSet: false } }, approvers: [], updatedAt: '2026-12-10T09:00:00Z' } };
  server.use(...buildDemoHandlers(API, state));
  const { container } = renderApp('/');
  const needs = await screen.findByRole('heading', { name: /Needs you/ });
  expect(screen.getByText('Understand your data, act on what is wrong, and prove it worked against a control group.')).toBeInTheDocument();
  const list = within(needs.closest('section') as HTMLElement);
  expect((await list.findByText('Online retail needs its columns confirmed')).closest('a')).toHaveAttribute('href', '/data/online_retail?tab=columns');
  expect(await list.findByText(/Review request: Webhook is turned off/)).toBeInTheDocument();
  const card = await screen.findByRole('link', { name: /Every stock code should have a correct description/ });
  expect(card).toHaveAttribute('href', '/programs/catalog-fill');
  expect(within(card).getByText('Live')).toBeInTheDocument();
  expect(await within(card).findByText('270')).toBeInTheDocument();
  expect(await within(card).findByText(/15 points more often than the control group/)).toBeInTheDocument();
  expect(screen.getByText(/Results update every day at 02:00 UTC/)).toBeInTheDocument();
  expect(screen.queryByText(/version|stage/i)).not.toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('a program that has not run offers a practice run, and the header offers a new program', async () => {
  server.use(...buildDemoHandlers(API));
  const { container } = renderApp('/');
  const [button] = await screen.findAllByRole('link', { name: 'Start a practice run' }, { timeout: 3000 });
  expect(screen.getAllByRole('link', { name: 'Start a practice run' }).map((a) => a.getAttribute('href'))).toContain('/programs/catalog-fill?tab=runs');
  expect(button.closest('li')).toHaveTextContent('Not run yet');
  expect(screen.queryByText(/records acted on in the last 7 days/)).not.toBeInTheDocument();
  const header = screen.getByRole('heading', { name: 'Your programs' }).parentElement as HTMLElement;
  expect(within(header).getByRole('link', { name: 'New program' })).toHaveAttribute('href', '/programs/new');
  await expectNoSeriousIssues(container);
});

test('a first-time person sees three steps and one button', async () => {
  server.use(http.get(`${API}/programs`, () => HttpResponse.json({ items: [] })), http.get(`${API}/datasets`, () => HttpResponse.json({ items: [] })), ...buildDemoHandlers(API));
  renderApp('/');
  const start = await screen.findByRole('heading', { name: 'Start here' });
  expect(within(start.closest('section') as HTMLElement).getAllByRole('listitem')).toHaveLength(3);
  expect(screen.getByRole('link', { name: 'Set up your first program' })).toHaveAttribute('href', '/programs/new');
});

test('a person with data but no program is not asked to add data', async () => {
  server.use(http.get(`${API}/programs`, () => HttpResponse.json({ items: [] })), ...buildDemoHandlers(API));
  renderApp('/');
  const first = await screen.findByRole('heading', { name: 'Your first program' });
  expect(within(first.closest('section') as HTMLElement).getAllByRole('listitem')).toHaveLength(2);
  expect(screen.queryByText(/Add your data/)).not.toBeInTheDocument();
  expect(screen.queryByRole('heading', { name: 'Start here' })).not.toBeInTheDocument();
});

test('home reads its parts in one call and asks for no part again', async () => {
  const asked: string[] = [];
  let home = '';
  server.use(
    http.get(`${API}/home`, ({ request }) => {
      home += new URL(request.url).search;
      return HttpResponse.json({ pipelines: [], insights: [], steady: [], needs: [{ id: 'online_retail', version: 1, needs: [] }], proposals: [] });
    }),
    http.get(`${API}/datasets/online_retail/needs`, () => {
      asked.push('needs');
      return HttpResponse.json({ id: 'online_retail', version: 1, needs: [] });
    }),
    ...buildDemoHandlers(API),
  );
  renderApp('/');
  await screen.findByRole('heading', { name: /Needs you/ });
  await screen.findByText(/Online retail needs its columns confirmed/);
  expect(decodeURIComponent(home)).toMatch(/needs=[a-z0-9_,]*online_retail/);
  expect(asked).toEqual([]);
});

test('attention helpers find runs, connections and apps', () => {
  const run = (status: string) => [{ runId: 'r1', mode: 'live', status, startedAt: '2026-12-10T00:00:00Z' }];
  expect(findRunItems('review-request', run('awaiting_approval'))[0].text).toBe('A real run of Review request waits for approval');
  expect(findRunItems('review-request', run('failed'))[0].text).toBe('The latest real run of Review request failed');
  expect(findRunItems('review-request', run('partially_succeeded'))[0].text).toBe('Some actions of the latest real run of Review request failed');
  expect(findRunItems('x', run('succeeded'))).toEqual([]);
  expect(findRunItems('x', [])).toEqual([]);
  expect(findConnectionItems('p', { hold: { url: 'u', enabled: false, reason: 'x', secretSet: false }, fix: { job: 'j', enabled: false, reason: 'x' } })[0].text).toMatch(/Hold, Fix is turned off/);
  expect(findConnectionItems('p', {})).toEqual([]);
  const app = { id: 'slack-ask', version: '1', publisher: 'p', summary: 's', runtime: 'lambda' as const, provides: { templates: [], channels: [], methods: [], connectors: [], models: [], panels: [] } };
  expect(findAppItems([{ ...app, installed: { appId: 'slack-ask', version: '1', registryVersion: 1, installedBy: 'a', installedAt: 'b', stackStatus: 'CREATE_FAILED' } }])[0].to).toBe('/apps/slack-ask');
  expect(findAppItems([app])).toEqual([]);
});

test('greeting and the next update', () => {
  expect(greet(8)).toBe('Good morning');
  expect(greet(13)).toBe('Good afternoon');
  expect(greet(20)).toBe('Good evening');
  expect(hoursToNextUpdate(new Date('2026-12-11T01:00:00Z'))).toBe(1);
  expect(hoursToNextUpdate(new Date('2026-12-11T03:00:00Z'))).toBe(23);
});

test('open data requests older than 30 days make one attention item', () => {
  const now = Date.parse('2026-12-13T00:00:00Z');
  const need = (sentAt: string, status: 'open' | 'accepted') => ({ needId: `n-${sentAt}`, source: 'template' as const, what: 'w', why: 'y', unlocks: [], reach: { rows: 1 }, effect: { measured: false }, status: 'open' as const, request: { channel: 'copy' as const, status, sentAt } });
  const old = { id: 'retail', version: 1, needs: [need('2026-11-01T00:00:00Z', 'open'), need('2026-11-02T00:00:00Z', 'open'), need('2026-12-10T00:00:00Z', 'open'), need('2026-10-01T00:00:00Z', 'accepted')] };
  expect(findStaleRequestItems([old], now)).toEqual([{ key: 'stale-requests', text: '2 data requests have waited for the data owner for more than 30 days', to: '/data/retail' }]);
  expect(findStaleRequestItems([{ ...old, needs: [old.needs[0]] }], now)[0].text).toMatch(/^One data request has/);
  expect(findStaleRequestItems([{ ...old, needs: [old.needs[2]] }], now)).toEqual([]);
});

test('home shows blocked and failing pipeline steps, so it never says nothing needs you while a step waits', async () => {
  server.use(http.get(`${API}/programs`, () => HttpResponse.json({ items: [] })), ...buildDemoHandlers(API));
  renderApp('/');
  const needs = await screen.findByRole('heading', { name: /Needs you/ });
  const [step] = await within(needs.closest('section') as HTMLElement).findAllByText(/^Quality issues are open on \d+ datasets: .+ Each one's Quality page lists the issues and who can fix them\.$/);
  expect(step.closest('a')).toHaveAttribute('href', '/data');
  expect(within(needs.closest('section') as HTMLElement).queryByText(/, step 3 Clean and resolve/)).not.toBeInTheDocument();
  expect(screen.queryByText(/Nothing needs you/)).not.toBeInTheDocument();
});

test('view as leader leads with the meaning line and pinned headline numbers, and the browser keeps the choice', async () => {
  window.localStorage.clear();
  server.use(...buildDemoHandlers(API));
  renderApp('/');
  await userEvent.click(await screen.findByRole('button', { name: 'Leader' }));
  expect(window.localStorage.getItem('ceap.viewAs')).toBe('leader');
  expect(await screen.findAllByRole('button', { name: /show the source/ })).not.toHaveLength(0);
  expect(screen.queryByRole('heading', { name: 'Your programs' })).not.toBeInTheDocument();
  window.localStorage.clear();
});

test('quality chores of many datasets fold into one line after the items only a person decides', () => {
  const chore = (name: string) => ({ key: `step-${name}-1-3`, text: `${name}, step 3 Clean and resolve: 1 quality issue open.`, to: `/data/${name}/quality`, chore: name });
  const run = { key: 'run-1', text: 'A run of Retail waits for approval', to: '/runs/1' };
  expect(groupChores([chore('Fin'), run])).toEqual([chore('Fin'), run]);
  expect(groupChores([chore('Fin'), chore('Olist'), run]).map((i) => i.text)).toEqual(['A run of Retail waits for approval', "Quality issues are open on 2 datasets: Fin and Olist. Each one's Quality page lists the issues and who can fix them."]);
  const many = groupChores(['Fin', 'Olist', 'Telco', 'Card', 'NYC'].map(chore));
  expect(many).toHaveLength(1);
  expect(many[0].text).toMatch(/^Quality issues are open on 5 datasets: Fin, Olist, Telco and 2 more\./);
});

test('home splits its reads into a few calls of at most five pipelines', () => {
  const mains = ['a', 'b', 'c', 'd', 'e', 'f', 'g'];
  const parts = splitHomeReads({ mains, ready: ['a', 'x'], grown: ['x'] });
  expect(parts).toEqual([{ pipelines: mains.slice(0, 5) }, { pipelines: ['f', 'g'] }, { proposals: mains.slice(0, 5) }, { proposals: ['f', 'g'] }, { needs: ['a', 'x'], insights: ['x'] }]);
});
