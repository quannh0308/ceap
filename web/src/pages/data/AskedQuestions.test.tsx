import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { buildDemoQuestions } from '../../demo/story';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { describeCost, rankWhy, type AskedQuestion } from './AskedQuestions';
import { RANK_MATHS } from '../../lib/rankWhy';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

test('Actions lists the questions CEAP asked with rank, method, readiness, cost, strength and SQL', async () => {
  renderApp('/data/olist_orders/actions');
  const list = await screen.findByRole('list', { name: 'Questions CEAP asked' });
  const card = within(list).getAllByRole('listitem')[0];
  expect(card).toHaveTextContent('Which payment type moves the most payment value?');
  expect(card).toHaveTextContent('Aggregate');
  expect(card).toHaveTextContent('Ready');
  expect(card).toHaveTextContent('Observed');
  expect(card).toHaveTextContent('Cost under 0.0001 USD');
  expect(within(card).getByText('SQL')).toBeInTheDocument();
  expect(within(card).getByText(/^Ranked 1: it covers/)).toBeInTheDocument();
  expect(card).not.toHaveTextContent(/score 0\.|rung|actionability/);
  expect(screen.getByRole('region', { name: 'What this data cannot answer' })).toHaveTextContent('Personal and key columns');
});

test('a role is saved only after Save and the confirm, and Cancel keeps the stored role', async () => {
  let puts = 0;
  server.events.on('request:start', ({ request }) => { if (request.method === 'PUT' && request.url.endsWith('/role')) puts += 1; });
  renderApp('/data/olist_orders/actions');
  const select = await screen.findByRole('combobox', { name: 'Role' });
  await userEvent.selectOptions(select, 'Finance');
  expect(puts).toBe(0);
  await userEvent.click(screen.getByRole('button', { name: 'Save' }));
  await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }));
  expect(puts).toBe(0);
  await userEvent.click(screen.getByRole('button', { name: 'Save' }));
  await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Save Finance' }));
  expect(await screen.findByText(/Someone picked this role/)).toBeInTheDocument();
  expect(puts).toBe(1);
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  server.events.removeAllListeners();
});

test('a cost reads in USD to four places', () => {
  expect(describeCost(0.00004)).toBe('under 0.0001 USD');
  expect(describeCost(0.0123)).toBe('0.0123 USD');
});

test('a proposed source shows its license, overlap and the questions it unlocks, and Load starts it', async () => {
  const proposal = {
    status: 'proposed', overlapMonths: 72, overlapFrom: '2011-01', overlapTo: '2016-12',
    unlocks: [{ questionId: 'weather_rides', rank: 4, text: 'Do rides and trip speed change on rain and snow days?', from: 'needs_enrichment', to: 'ready' }],
    source: { id: 'weather_central_park', title: 'Daily weather, Central Park (GHCN-Daily USW00094728)', license: 'public domain', terms: 'https://www.ncei.noaa.gov/pub/data/ghcn/daily/readme.txt',
      key: 'date', from: '2011-01-01', to: '2016-12-31', refresh: 'fixed past range; no refresh', size: 'about 2,192 days', load: 'import', dataset: 'weather_central_park', unlocks: 'rides on rain days', costUsd: 0.75 },
  };
  let loaded = '';
  server.use(
    http.get(`${API}/datasets/:id/asked`, () => HttpResponse.json({ ...buildDemoQuestions('olist_orders', ''), enrichments: [proposal],
      checks: [{ source: 'point_to_zone', needed: false, reason: 'pu_location_id holds a zone id in 72 of 72 months' }] })),
    http.post(`${API}/datasets/:id/enrichments/:source`, ({ params }) => {
      loaded = String(params.source);
      return HttpResponse.json({ ...proposal, status: 'loading', dataset: 'weather_central_park', version: 1 }, { status: 202 });
    }),
  );
  renderApp('/data/olist_orders/actions');
  const section = await screen.findByRole('region', { name: 'Outside data CEAP proposes' });
  expect(section).toHaveTextContent('public domain');
  expect(section).toHaveTextContent('72 months overlap, 2011-01 to 2016-12');
  expect(section).toHaveTextContent('Question 4: Do rides and trip speed change on rain and snow days? (Needs enrichment to Ready)');
  expect(section).toHaveTextContent('point_to_zone: not needed');
  await userEvent.click(within(section).getByRole('button', { name: 'Load weather_central_park' }));
  await vi.waitFor(() => expect(loaded).toBe('weather_central_park'));
});

test('while CEAP asks in the background the page says so, then shows the questions on a later read', async () => {
  let reads = 0;
  server.use(http.get(`${API}/datasets/:id/asked`, () => {
    reads += 1;
    if (reads === 1) return HttpResponse.json({ id: 'olist_orders', status: 'asking', reason: 'CEAP is asking the questions of this data now.', roles: [], goals: [], asked: [], cannot: [] });
    return HttpResponse.json(buildDemoQuestions('olist_orders', ''));
  }));
  renderApp('/data/olist_orders/actions');
  expect(await screen.findByText('CEAP is asking the questions of this data now.')).toBeInTheDocument();
  expect(await screen.findByRole('list', { name: 'Questions CEAP asked' }, { timeout: 8000 })).toBeInTheDocument();
}, 15_000);

test('a measurement shape with null lists still shows its Actions page', async () => {
  server.use(
    http.get(`${API}/datasets/:id/asked`, () => HttpResponse.json({ id: 'olist_orders', status: 'ready', shape: 'measurement', roles: null, goals: null, asked: null, cannot: null, queries: 0, costUsd: 0 })),
    http.get(`${API}/datasets/:id/actions`, () => HttpResponse.json({ id: 'olist_orders', actions: null })),
  );
  renderApp('/data/olist_orders/actions');
  expect(await screen.findByText(/0 questions from 0 cube queries/)).toBeInTheDocument();
  expect(screen.queryByRole('region', { name: 'What this data cannot answer' })).not.toBeInTheDocument();
  expect(screen.getByRole('heading', { name: 'Actions' })).toBeInTheDocument();
});

test('the customer view says why a question ranks in one sentence, with no score maths', () => {
  const q = { rank: 2, why: ['value 0.63: covers 63% of payments', 'confidence 0.30: aggregate rung 0.3, scaled 1.00 for 1,000,000 rows',
    'actionability 0.3: the finance team acts on this, not you, the risk lead, so it ranks lower'] } as unknown as AskedQuestion;
  expect(rankWhy(q)).toBe('Ranked 2: it covers 63% of payments, and the finance team acts on this, not you, the risk lead, so it ranks lower.');
});

test('every ranked list on Actions says why in one wording, and the maths shows only after Engineer view is picked on the page', async () => {
  localStorage.setItem('ceap.pipelineView', 'customer');
  renderApp('/data/olist_orders/actions');
  await screen.findByRole('list', { name: 'Questions CEAP asked' });
  const lines = await waitForRankLines();
  for (const l of lines) {
    expect(l.textContent).toMatch(/^Ranked \d+(: |\.)/);
    expect(l.textContent).not.toMatch(RANK_MATHS);
  }
  const engineer = screen.queryAllByRole('button', { name: 'Engineer view' });
  if (engineer.length > 0) {
    await userEvent.click(engineer[0]);
    expect(await screen.findAllByText(/^Why rank 1: score/)).not.toHaveLength(0);
  }
});

async function waitForRankLines(): Promise<HTMLElement[]> {
  await screen.findAllByText(/^Ranked 1: /);
  return Array.from(document.querySelectorAll<HTMLElement>('.rank-why'));
}
