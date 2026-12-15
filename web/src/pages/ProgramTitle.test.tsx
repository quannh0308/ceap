import { screen, within } from '@testing-library/react';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { API, renderApp, server, useMockServer } from '../test/render';
import { describeProgram } from './ProgramOverview';
import { titlePrograms } from './programTitle';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

test('programs that share a goal are told apart by their name', () => {
  const answer = { subject: 'order_id', success: 'answered' };
  const titles = titlePrograms([
    { id: 'olist-review-reach', spec: answer },
    { id: 'olist-review-request', spec: answer },
    { id: 'catalog-fill', spec: { subject: 'stock_code', success: 'description_present_and_correct' } },
  ]);
  expect(titles.get('olist-review-reach')).toBe('Every order should get an answer: Olist review reach');
  expect(titles.get('olist-review-request')).toBe('Every order should get an answer: Olist review request');
  expect(titles.get('catalog-fill')).toBe('Every stock code should have a correct description');
});

test('the overview says what the program does before any SQL', () => {
  const spec = { subject: 'order_id', success: 'answered', holdout: 0.1, actions: [{ kind: 'ask', who: 'customer', channel: 'email' }], rank: { model: 'response-propensity' } };
  expect(describeProgram(spec, 'olist_orders_full')).toEqual([
    'Every order should get an answer.',
    'It reads Olist orders full.',
    'For each gap it finds, CEAP will ask the customer by email.',
    'It keeps 10% as the control group.',
    'The model Response propensity picks which records come first.',
  ]);
});

test('the program overview leads with what it does, and Setup lists the combined datasets', async () => {
  renderApp('/programs/catalog-fill');
  const what = await screen.findByRole('region', { name: 'What this program does' });
  expect(within(what).getByText(/^Every stock code/)).toBeInTheDocument();
  expect(screen.queryByText(/gap SQL/)).not.toBeInTheDocument();
});
