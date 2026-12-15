import { screen, within } from '@testing-library/react';
import { buildDemoHandlers, createDemoState, type DemoState } from '../demo/handlers';
import { API, renderApp, server, useMockServer } from '../test/render';
import { describeUse } from './CombinedDatasets';

useMockServer();

let state: DemoState;
beforeEach(() => {
  state = createDemoState();
  state.programs['catalog-fill'] = { ...state.programs['catalog-fill'], joins: { buyers: 'olist_orders' } };
  server.use(...buildDemoHandlers(API, state));
});

test('the program setup lists the datasets it combines', async () => {
  renderApp('/programs/catalog-fill?tab=setup');
  expect(await screen.findByText('Catalog fill, uses Online retail combined with Olist orders')).toBeInTheDocument();
  const list = await screen.findByRole('list', { name: 'Combined datasets' });
  expect(within(list).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['Online retail (main dataset)', 'Olist orders (joined as buyers)']);
});

test('the dataset page lists the programs that read it', async () => {
  renderApp('/data/olist_orders/details/tables');
  const list = await screen.findByRole('list', { name: 'Programs that read this dataset' });
  expect(within(list).getByText('Catalog fill').closest('li')?.textContent).toBe('Catalog fill (joined as buyers)');
});

test('describeUse names the main dataset, a join or nothing', () => {
  const p = { dataset: 'a', joins: { people: 'b' } };
  expect([describeUse('a', p), describeUse('b', p), describeUse('c', p), describeUse('b', { dataset: 'a' })]).toEqual(['main dataset', 'joined as people', '', '']);
});
