import { screen, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { API, renderApp, server, useMockServer } from '../../test/render';

useMockServer();

beforeEach(() => server.use(...buildDemoHandlers(API)));

test('a classify recipe on people reads Predict who and one on the rows of a table Predict which', async () => {
  const recipes = [
    { recipeId: 'leavers', title: 'Subscribers who leave', purpose: 'classify', unit: 'subscribers', unitKind: 'subscriber' },
    { recipeId: 'fraud-rows', title: 'Card payments that are fraud', purpose: 'classify', unit: 'card payments', unitKind: 'row' },
  ];
  server.use(http.get(`${API}/families/:id/recipes`, () => HttpResponse.json({ recipes })));
  renderApp('/data/online_retail_full/recipes');
  const list = await screen.findByRole('region', { name: 'Recipes' });
  const row = (title: string) => within(list).getByText(title).closest('li')!;
  expect(within(row('Subscribers who leave')).getByText('Predict who')).toBeInTheDocument();
  expect(within(row('Card payments that are fraud')).getByText('Predict which')).toBeInTheDocument();
});
