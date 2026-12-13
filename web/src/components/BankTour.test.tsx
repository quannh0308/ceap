import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { seedDemoRuns } from '../demo/runs';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { BANK_TOUR, readTourReached, readTourStep, saveTourStep, TOUR_ENDED } from './tour';

useMockServer();

beforeEach(() => {
  localStorage.clear();
  server.use(...buildDemoHandlers(API, seedDemoRuns(createDemoState())));
});

test('the tour shows only in demo mode', () => {
  renderApp('/');
  expect(screen.queryByRole('region', { name: 'Retail bank tour' })).not.toBeInTheDocument();
});

test('the tour walks five steps by keyboard and counts how far it got', async () => {
  const { container } = renderApp('/', { config: { demo: true } });
  const tour = screen.getByRole('region', { name: 'Retail bank tour' });
  await userEvent.tab();
  await userEvent.click(within(tour).getByRole('button', { name: 'Start the tour' }));
  expect(tour).toHaveTextContent('Step 1 of 5');
  expect(await screen.findByRole('heading', { level: 1, name: /paysim/i })).toBeInTheDocument();
  for (let i = 1; i < BANK_TOUR.length; i += 1) await userEvent.click(within(tour).getByRole('button', { name: 'Next' }));
  expect(tour).toHaveTextContent('Step 5 of 5');
  expect(readTourReached()).toBe(5);
  await expectNoSeriousIssues(container);
  await userEvent.click(within(tour).getByRole('button', { name: 'Finish' }));
  expect(screen.queryByRole('region', { name: 'Retail bank tour' })).not.toBeInTheDocument();
});

test('a skipped tour stays away and the count never goes down', () => {
  saveTourStep(2);
  saveTourStep(0);
  expect(readTourReached()).toBe(3);
  saveTourStep(TOUR_ENDED);
  expect(readTourStep()).toBe(TOUR_ENDED);
  expect(readTourReached()).toBe(3);
});

test('settings about shows the local count in demo mode', async () => {
  saveTourStep(1);
  renderApp('/settings/about', { config: { demo: true } });
  expect(await screen.findByText(/Reached step 2 of 5 in this browser/)).toBeInTheDocument();
});
