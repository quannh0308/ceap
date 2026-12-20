import { screen } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { latestRealRun, programStatus } from '../api/queries';
import { buildDemoHandlers } from '../demo/handlers';
import { API, renderApp, server, useMockServer } from '../test/render';
import { describeProgram } from './ProgramOverview';
import { STATUS_LABELS } from './ProgramPage';

useMockServer();

const run = (mode: string, startedAt = '2026-12-20T10:00:00Z') => ({ runId: `${mode}-${startedAt}`, mode, status: 'succeeded', startedAt }) as never;

test('runs that replay stored answers read as practice with no contact column, and still count as the real runs', () => {
  expect(programStatus([run('replay'), run('dry_run')])).toBe('replay');
  expect(STATUS_LABELS[programStatus([run('replay')])]).toBe('Practice, no contact column');
  expect(programStatus([run('replay'), run('live')])).toBe('live');
  expect(latestRealRun([run('dry_run', '2026-12-20T12:00:00Z'), run('replay')])).toMatchObject({ mode: 'replay' });
});

test('a program whose runs replay says it would ask and that nothing is sent', () => {
  const spec = { subject: 'order_id', actions: [{ kind: 'ask', who: 'customer', channel: 'email' }] };
  expect(describeProgram(spec, 'olist_orders_full')[2]).toBe('For each gap it finds, CEAP will ask the customer by email.');
  expect(describeProgram(spec, 'olist_orders_full', true)[2]).toBe('For each gap it finds, CEAP would ask the customer by email. The data has no contact column, so its runs send nothing: they replay the answers the data already holds.');
});

test('a stage alarm shows on Settings', async () => {
  const alarm = { name: 'ceap-dev-slo-latency', description: 'The API p95 latency was above 300 ms over the last hour.', since: '2026-12-13T09:00:00Z' };
  server.use(http.get(`${API}/alarms`, () => HttpResponse.json({ items: [alarm] })), ...buildDemoHandlers(API));
  renderApp('/settings/about');
  expect(await screen.findByRole('heading', { name: 'Stage alarms (1)' })).toBeInTheDocument();
  expect(screen.getByText(alarm.description)).toBeInTheDocument();
});
