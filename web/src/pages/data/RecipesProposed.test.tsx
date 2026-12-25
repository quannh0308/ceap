import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { API, renderApp, server, useMockServer } from '../../test/render';

useMockServer();

beforeEach(() => server.use(...buildDemoHandlers(API)));

const why = 'CEAP proposed this recipe on 25 December 2026 from its own reading of your data. Nothing runs or is sent until you approve it; approving makes version 1 live and starts its first run.';
const recipes = [
  { recipeId: 'label-cards-is-fraud', title: 'Learn which payments are fraud', purpose: 'classify', unit: 'card', proposed: true, proposedWhy: why },
  { recipeId: 'anomalies-cards', title: 'Find the unusual payments', purpose: 'anomaly', unit: 'dataset', proposed: true, proposedWhy: why },
];

test('proposed recipes list apart with their reason, and Approve makes one live and trains it unless it only finds', async () => {
  const calls: string[] = [];
  server.use(
    http.get(`${API}/families/:id/recipes`, () => HttpResponse.json({ recipes })),
    http.post(`${API}/families/:id/recipes/:rid/accept`, async ({ params, request }) => {
      calls.push(`accept ${String(params.rid)} ${JSON.stringify(await request.json())}`);
      return HttpResponse.json({ move: { kind: 'accept', to: { recipeVersion: 1, modelVersion: 0 }, by: 'admin', at: '2026-12-25T16:00:00Z', reason: 'accepted on the recipe page' } });
    }),
    http.post(`${API}/families/:id/recipes/:rid/runs`, async ({ params, request }) => {
      calls.push(`run ${String(params.rid)} ${JSON.stringify(await request.json())}`);
      return HttpResponse.json({ runId: 'r-1', flow: 'train' });
    }),
  );
  renderApp('/data/online_retail_full/recipes');
  const card = await screen.findByRole('region', { name: 'Proposed recipes' });
  expect(within(card).getByText('Proposed by CEAP (2)')).toBeInTheDocument();
  expect(within(card).getAllByText(/Nothing runs or is sent until you approve it/)).toHaveLength(2);
  expect(screen.queryByRole('region', { name: 'Recipes' })).toBeNull();
  const buttons = within(card).getAllByRole('button', { name: 'Approve' });
  await userEvent.click(buttons[0]);
  await vi.waitFor(() => expect(calls).toEqual(['accept label-cards-is-fraud {"recipeVersion":1}', 'run label-cards-is-fraud {"flow":"train"}']));
  await userEvent.click(buttons[1]);
  await vi.waitFor(() => expect(calls).toHaveLength(3));
  expect(calls[2]).toBe('accept anomalies-cards {"recipeVersion":1}');
});
