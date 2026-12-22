import { screen, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { generalWords } from './PackCard';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

test('with no clear pack the card offers the top two and says CEAP reads it with the general pack', async () => {
  server.use(http.get(`${API}/families/:id/packs`, () => HttpResponse.json({
    id: 'paysim', packs: ['general@1.0.0'], confirmed: false,
    offers: [{ pack: 'bank@1.1.0', reason: '4 of 19 columns match the bank pack' }, { pack: 'shop@1.1.0', reason: '4 of 19 columns match the shop pack' }],
  })));
  renderApp('/data/paysim');
  const pack = await screen.findByRole('region', { name: 'Role pack' });
  expect(pack).toHaveTextContent('No pack fits this data clearly, so CEAP reads it with the general pack.');
  expect(pack).toHaveTextContent('Bank: 4 of 19 columns match the bank pack.');
  expect(within(pack).getByRole('button', { name: 'Use the Shop pack' })).toBeEnabled();
});

test('a pack the evidence chose is in use and asks to be confirmed', async () => {
  server.use(http.get(`${API}/families/:id/packs`, () => HttpResponse.json({
    id: 'paysim', packs: ['general@1.0.0', 'bank@1.1.0'], confirmed: false, offers: [],
    suggestion: { pack: 'bank@1.1.0', reason: '11 of 11 columns match the bank pack, and isFraud reads as its label' },
  })));
  renderApp('/data/paysim');
  const pack = await screen.findByRole('region', { name: 'Role pack' });
  expect(pack).toHaveTextContent('CEAP reads this data with the Bank pack, from the data itself: 11 of 11 columns match the bank pack, and isFraud reads as its label.');
  expect(within(pack).getByRole('button', { name: 'Confirm the Bank pack' })).toBeEnabled();
});

test('with no pack over the match bar the card says the general pack is used and offers no pack', async () => {
  server.use(http.get(`${API}/families/:id/packs`, () => HttpResponse.json({
    id: 'paysim', packs: ['general@1.0.0'], confirmed: false, offers: [],
    closest: { pack: 'bank@1.1.0', reason: '4 of 19 columns match the bank pack' },
  })));
  renderApp('/data/paysim');
  const pack = await screen.findByRole('region', { name: 'Role pack' });
  expect(pack).toHaveTextContent("No ready-made question set fits this data's columns, so CEAP asks general questions.");
  expect(within(pack).queryByRole('button')).toBeNull();
});

test('data no role pack fits reads as the kind of data the brief named', () => {
  expect(generalWords({ state: 'picked', title: 'city taxi trips' })).toBe('CEAP reads this data as city taxi trips. No ready-made question set fits it yet, so it asks general questions.');
  expect(generalWords({ state: 'other' })).toBe("No ready-made question set fits this data's columns, so CEAP asks general questions.");
});
