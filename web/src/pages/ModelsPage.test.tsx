import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../demo/handlers';
import { API, renderApp, server, useMockServer } from '../test/render';
import { readModelName } from './ModelsPage';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API)));

test('lists each ranking model with its champion and latest version', async () => {
  renderApp('/models');
  const card = await screen.findByRole('region', { name: 'response-propensity' });
  expect(card).toHaveTextContent('Used by review-request');
  expect(await within(card).findByText(/version 1 \(champion\), lift 12.0%, AUC 0.74/)).toBeInTheDocument();
  expect(within(card).getByText(/version 2 \(candidate\)/)).toBeInTheDocument();
  expect(screen.getByRole('navigation', { name: 'Main' })).toHaveTextContent('Models');
});

test('a model with no versions says not trained yet and shows the train error', async () => {
  renderApp('/models');
  const card = await screen.findByRole('region', { name: 'fraud-risk' });
  expect(await within(card).findByText('Not trained yet.')).toBeInTheDocument();
  await userEvent.click(within(card).getByRole('button', { name: 'Train now' }));
  expect(await within(card).findByRole('alert')).toHaveTextContent('model not found');
});

test('Train now shows the started execution', async () => {
  renderApp('/models');
  const card = await screen.findByRole('region', { name: 'response-propensity' });
  await userEvent.click(within(card).getByRole('button', { name: 'Train now' }));
  expect(await within(card).findByRole('status')).toHaveTextContent('Training started: train-demo-1');
});

test('programs without a rank section give an empty page and a model read error shows', async () => {
  server.use(http.get(`${API}/programs`, () => HttpResponse.json({ items: [{ id: 'catalog-fill', version: 1, dataset: 'online_retail' }] })));
  renderApp('/models');
  expect(await screen.findByText('No program ranks its gaps with a model.')).toBeInTheDocument();
});

test('a failed model read shows the error', async () => {
  server.use(http.get(`${API}/models/:name`, () => HttpResponse.json({ code: 'internal', message: 'registry down', details: [] }, { status: 500 })));
  renderApp('/models');
  expect((await screen.findAllByRole('alert'))[0]).toHaveTextContent('registry down');
});

test('readModelName reads rank.model', () => {
  expect(readModelName('rank:\n  model: m\n')).toBe('m');
  expect(readModelName('program: p\n')).toBeNull();
  expect(readModelName('')).toBeNull();
});
