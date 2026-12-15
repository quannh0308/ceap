import userEvent from '@testing-library/user-event';
import { screen, within } from '@testing-library/react';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { API, renderApp, server, useMockServer } from '../test/render';
import { percentOf } from './GroupRoles';

useMockServer();
beforeEach(() => {
  localStorage.clear();
  server.use(...buildDemoHandlers(API, createDemoState()));
});

test('the columns tab shows tagged roles with confidence and who tagged them', async () => {
  renderApp('/data/online_retail_full?tab=columns');
  const card = (await screen.findByRole('heading', { name: 'Roles CEAP tagged' })).closest('section') as HTMLElement;
  expect(within(card).getByText('71%')).toBeInTheDocument();
  expect(within(card).getByText('Similar columns')).toBeInTheDocument();
});

test('a found link is joined with one click', async () => {
  renderApp('/data/online_retail_full/details/tables');
  const card = (await screen.findByRole('heading', { name: 'Tables linked to this data' })).closest('section') as HTMLElement;
  expect(within(card).getByText('83%')).toBeInTheDocument();
  await userEvent.click(within(card).getByRole('button', { name: 'Use this link' }));
  expect(await within(card).findByText('Confirmed by a person')).toBeInTheDocument();
});

test('percentOf rounds to whole percents', () => {
  expect(percentOf(0.333)).toBe('33%');
});
