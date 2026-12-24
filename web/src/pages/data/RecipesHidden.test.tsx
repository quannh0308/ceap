import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { modelFact } from './Recipes';
import { rejectWords } from './recipeWords';

useMockServer();

beforeEach(() => server.use(...buildDemoHandlers(API)));

const recipes = [
  { recipeId: 'pick-buyers', title: 'Pick buyers', purpose: 'classify', championMetric: 'AUC 0.7918' },
  { recipeId: 'pick-buyers-2', title: 'Pick buyers', purpose: 'classify', duplicateOf: 'pick-buyers', hidden: true, hiddenWhy: 'Same title and purpose as a recipe CEAP keeps listed.' },
  { recipeId: 'review-writer', title: 'The buyer writes a review with text', purpose: 'classify', hidden: true, hiddenWhy: 'It needs a reviews table with a review text, which this data does not have.' },
  { recipeId: 'anomalies', title: 'Unusual days', purpose: 'anomaly' },
  { recipeId: 's50-fixture', title: 'Fixture buyers', purpose: 'classify', test: true },
];

test('hidden, twin and test recipes fold away, a twin names the recipe CEAP keeps, and Hide asks the server', async () => {
  let hid: unknown;
  server.use(
    http.get(`${API}/families/:id/recipes`, () => HttpResponse.json({ recipes })),
    http.post(`${API}/families/:id/recipes/:rid/hide`, async ({ params, request }) => {
      hid = { rid: params.rid, ...(await request.json() as object) };
      return HttpResponse.json({ hidden: true });
    }),
  );
  renderApp('/data/online_retail_full/recipes');
  const list = await screen.findByRole('region', { name: 'Recipes' });
  expect(within(list).queryByText('The buyer writes a review with text')).toBeNull();
  expect(within(list).queryByText(/Same title/)).toBeNull();
  expect(within(list).getByText(/ranks 79 of 100 pairs/)).toBeInTheDocument();
  expect(within(list).getByText('unusual days')).toBeInTheDocument();
  const hidden = screen.getByText('Hidden recipes (2)').closest('details')!;
  expect(hidden).not.toHaveAttribute('open');
  expect(within(hidden).getByText(/Same title and purpose as/)).toHaveTextContent('Same title and purpose as Pick buyers, which CEAP keeps listed.');
  expect(within(hidden).getAllByRole('button', { name: 'Show it again' })).toHaveLength(1);
  expect(hidden).toHaveTextContent('Hidden: It needs a reviews table with a review text');
  expect(screen.getByText('Test recipes (1)')).toBeInTheDocument();
  await userEvent.click(within(list).getAllByRole('button', { name: 'Hide' })[0]);
  await vi.waitFor(() => expect(hid).toEqual({ rid: 'pick-buyers', hidden: true }));
});

test('a filter reason key reads in words, a business rule by its name', () => {
  expect(rejectWords({ 'rule:enough_rides': 2282, trust_hold: 6 })).toBe('2,282 that break the rule "enough rides", 6 held back by a trust check');
});

test('a forecast error and a ranking score read with their own labels', () => {
  expect(modelFact({ recipeId: 'a', title: 'a', purpose: 'forecast' })).toEqual({ label: 'Live model error', words: 'not measured yet' });
  expect(modelFact({ recipeId: 'a', title: 'a', purpose: 'forecast', championMetric: 'WAPE 11.2% on rides, days 1-7' })).toEqual({ label: 'Live model error', words: 'Off by 11.2% on rides, days 1 to 7' });
  expect(modelFact({ recipeId: 'a', title: 'a', purpose: 'classify', championMetric: 'AUC 0.792' }).words).toBe('ranks 79 of 100 pairs the right way round (AUC 0.79)');
});
