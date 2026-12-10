import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../demo/handlers';
import { buildDemoPreview } from '../demo/runs';
import { buildDemoReadout } from '../demo/readouts';
import { API, renderApp, server, useMockServer } from '../test/render';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API)));

function serveRun(status: string) {
  server.use(http.get(`${API}/runs/:id`, ({ params }) => HttpResponse.json({ runId: params.id, programId: 'review-request', programVersion: 3, mode: 'live', status, preview: buildDemoPreview('review-request'), error: null })));
}

test('an awaiting run shows the preview totals and approves', async () => {
  serveRun('awaiting_approval');
  let decision = '';
  server.use(http.post(`${API}/runs/:id/approve`, async ({ request }) => {
    decision = ((await request.json()) as { decision: string }).decision;
    return HttpResponse.json({ runId: 'r1', status: 'running', approvedBy: 'ana', approvedAt: '2026-12-10T09:00:00Z' });
  }));
  renderApp('/runs/r1');
  expect(await screen.findByText(/412 gaps in 3000 rows/)).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Approve' }));
  expect(await screen.findByText('Run is now running')).toBeInTheDocument();
  expect(decision).toBe('approve');
});

test('reject sends the reject decision', async () => {
  serveRun('awaiting_approval');
  let decision = '';
  server.use(http.post(`${API}/runs/:id/approve`, async ({ request }) => {
    decision = ((await request.json()) as { decision: string }).decision;
    return HttpResponse.json({ runId: 'r1', status: 'rejected', approvedBy: 'ana', approvedAt: '2026-12-10T09:00:00Z' });
  }));
  renderApp('/runs/r1');
  await userEvent.click(await screen.findByRole('button', { name: 'Reject' }));
  expect(await screen.findByText('Run is now rejected')).toBeInTheDocument();
  expect(decision).toBe('reject');
});

test('a non-approver sees the 403 reason and both buttons disabled', async () => {
  serveRun('awaiting_approval');
  server.use(http.post(`${API}/runs/:id/approve`, () => HttpResponse.json({ code: 'not_an_approver', message: 'not_an_approver', details: [] }, { status: 403 })));
  renderApp('/runs/r1');
  await userEvent.click(await screen.findByRole('button', { name: 'Approve' }));
  expect(await screen.findByText('You cannot approve this run: not_an_approver')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Approve' })).toBeDisabled();
  expect(screen.getByRole('button', { name: 'Reject' })).toBeDisabled();
});

test('a 409 shows the error and keeps the buttons', async () => {
  serveRun('awaiting_approval');
  server.use(http.post(`${API}/runs/:id/approve`, () => HttpResponse.json({ code: 'run_not_awaiting_approval', message: 'the run is not awaiting approval', details: [] }, { status: 409 })));
  renderApp('/runs/r1');
  await userEvent.click(await screen.findByRole('button', { name: 'Approve' }));
  expect(await screen.findByText('the run is not awaiting approval')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Approve' })).toBeEnabled();
});

test.each(['running', 'succeeded', 'failed', 'rejected'])('a %s run shows its status and no buttons', async (status) => {
  serveRun(status);
  renderApp('/runs/r1');
  expect(await screen.findByText(status, { selector: 'strong' })).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
});

test('a missing run shows the error', async () => {
  renderApp('/runs/nope');
  expect(await screen.findByRole('alert')).toHaveTextContent('run not found');
});

test('results list the runs and show the readout', async () => {
  renderApp('/programs/catalog-fill/preview');
  await userEvent.click(screen.getByRole('button', { name: 'Preview' }));
  await screen.findByText(/412 gaps/);
  renderApp('/programs/catalog-fill/results');
  expect(await screen.findByText('Lift 15.0% (95% CI 6.0% to 24.0%)')).toBeInTheDocument();
  expect(screen.getByText(/ask: 640 executed, 38.0% success/)).toBeInTheDocument();
  expect(screen.queryByRole('region', { name: 'Model' })).toBeNull();
});

test('results show the model, hold and fix sections when present', async () => {
  server.use(http.get(`${API}/programs/:id/readout`, () => HttpResponse.json({
    ...buildDemoReadout('review-request'),
    fraud: { treated: { payments: 900, lossPer1000: 1.2, frictionPer1000: 3 }, holdout: { payments: 100, lossPer1000: 4.1, frictionPer1000: 0 }, released: 30, kept: 8, timedOut: 2 },
    timeToFix: { treated: { closed: 20, medianHours: 6, p90Hours: 20 }, holdout: { closed: 2, medianHours: null, p90Hours: null }, closedByFix: 12, closedByRoute: 8, closedByNone: 2, open: 3 },
    warnings: ['few holdout outcomes'],
  })));
  renderApp('/programs/review-request/results');
  expect(await screen.findByRole('region', { name: 'Model' })).toHaveTextContent('Champion version 2');
  expect(screen.getByRole('region', { name: 'Hold' })).toHaveTextContent('Released 30, kept 8, timed out 2');
  expect(screen.getByRole('region', { name: 'Fix' })).toHaveTextContent('holdout n/a');
  expect(screen.getByText('few holdout outcomes')).toBeInTheDocument();
});

test('starting a live run opens its approval page', async () => {
  renderApp('/programs/review-request/results');
  await userEvent.click(screen.getByRole('button', { name: 'Start a live run' }));
  expect(await screen.findByRole('heading', { name: /Stage 7: Approve run r-demo-001/ })).toBeInTheDocument();
  await userEvent.click(await screen.findByRole('button', { name: 'Approve' }));
  expect(await screen.findByText('succeeded', { selector: 'strong' })).toBeInTheDocument();
});

test('readout and start errors show alerts', async () => {
  server.use(
    http.get(`${API}/programs/:id/readout`, () => HttpResponse.json({ code: 'insufficient', message: 'no runs yet', details: [] }, { status: 404 })),
    http.post(`${API}/programs/:id/runs`, () => HttpResponse.json({ code: 'conflict', message: 'run active', details: [] }, { status: 409 })),
  );
  renderApp('/programs/x/results');
  expect(await screen.findByText('no runs yet')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Start a live run' }));
  expect(await screen.findByText('run active')).toBeInTheDocument();
});
