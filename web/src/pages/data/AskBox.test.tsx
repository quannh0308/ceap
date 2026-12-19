import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { describeCost, describeData } from './AskBox';
import { buildDemoAnswer } from '../../demo/asks';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

async function askIt(text: string) {
  const card = await screen.findByRole('region', { name: 'What your data can answer' });
  await userEvent.type(within(card).getByLabelText('Ask CEAP in your own words'), `${text}{Enter}`);
  return card;
}

test('a free ask shows what CEAP read, the answer, its strength, data, cost, hidden groups and its SQL', async () => {
  const { container } = renderApp('/data/paysim');
  const card = await askIt('How many rows did 2016 lose?');
  const answer = await within(card).findByRole('region', { name: "CEAP's answer" });
  expect(answer).toHaveTextContent('CEAP read this as: the count of rows in paysim data');
  expect(answer).toHaveTextContent('4,120 fewer rows (-6.1%)');
  expect(answer).toHaveTextContent('Observed');
  expect(answer).toHaveTextContent('Data version 3, data to 2016-12-31. Cost under 0.01 USD.');
  expect(answer).toHaveTextContent('2 small groups hidden.');
  expect(within(answer).getByText('The SQL CEAP ran')).toBeInTheDocument();
  await userEvent.click(within(answer).getByRole('button', { name: 'Run again' }));
  expect(await within(card).findByText(/Asked before on 2026-12-17/)).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('an ambiguous ask offers readings, and a pick answers it', async () => {
  renderApp('/data/paysim');
  const card = await askIt('busiest hour');
  const pick = await within(card).findByRole('button', { name: 'CEAP read this as: the count of rows by day' });
  await userEvent.click(pick);
  expect(await within(card).findByText(/4,120 fewer rows/)).toBeInTheDocument();
});

test('a running ask polls until its answer is ready, and a refusal says why', async () => {
  renderApp('/data/paysim');
  const card = await askIt('a slow question');
  expect(await within(card).findByText(/4,120 fewer rows/, {}, { timeout: 4000 })).toBeInTheDocument();
  await userEvent.clear(within(card).getByLabelText('Ask CEAP in your own words'));
  await userEvent.type(within(card).getByLabelText('Ask CEAP in your own words'), 'rides of one rider{Enter}');
  expect(await within(card).findByText('No rider id: CEAP cannot follow a rider.')).toBeInTheDocument();
});

test('the words helpers', () => {
  expect(describeCost(0)).toBe('No new cost');
  expect(describeCost(0.004)).toBe('Cost under 0.01 USD');
  expect(describeCost(0.25)).toBe('Cost 0.25 USD');
  expect(describeData({ ...buildDemoAnswer('x', 'a'), dataDate: undefined })).toBe('Data version 3');
});
