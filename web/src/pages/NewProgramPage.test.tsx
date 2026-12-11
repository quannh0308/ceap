import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState, type DemoState } from '../demo/handlers';
import { seedDemoRuns } from '../demo/runs';
import { clearDraft, DRAFT_KEY, loadDraft, saveDraft } from '../lib/draft';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { readNotes } from './NewProgramPage';
import { describeLimits, describeMissing } from './NewProgramSteps';

useMockServer();

let state: DemoState;
beforeEach(() => {
  localStorage.clear();
  state = seedDemoRuns(createDemoState());
  server.use(...buildDemoHandlers(API, state));
});

async function next() {
  await userEvent.click(screen.getByRole('button', { name: 'Next' }));
}

test('the flow walks from data to the first real run without typing an id', async () => {
  const { container } = renderApp('/programs/new');
  expect(screen.getByRole('progressbar', { name: 'Step 1 of 6' })).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled();
  await userEvent.click(await screen.findByRole('button', { name: /Online retail(?! full)/ }));
  await expectNoSeriousIssues(container);
  await next();
  await userEvent.click(screen.getByRole('button', { name: 'Every product should have a description' }));
  expect(screen.getByLabelText('Your goal in one sentence')).toHaveValue('Every product should have a description');
  expect(await screen.findByRole('list', { name: 'Ready-made programs' })).toBeInTheDocument();
  await next();
  expect(await screen.findByRole('heading', { name: 'Every stock code should have a correct description' })).toBeInTheDocument();
  expect(screen.getByText(/except discontinued/)).toBeInTheDocument();
  expect(screen.getByText('Show the files')).toBeInTheDocument();
  expect(JSON.parse(localStorage.getItem(DRAFT_KEY) ?? '{}').step).toBe(2);
  await next();
  await userEvent.click(await screen.findByRole('button', { name: 'Start the practice run' }));
  expect(await screen.findByText(/Nothing was changed/)).toBeInTheDocument();
  await next();
  expect(await screen.findByRole('region', { name: 'Ask connection' })).toBeInTheDocument();
  await next();
  await userEvent.click(await screen.findByRole('button', { name: 'Start a real run' }));
  expect(screen.getByRole('dialog')).toHaveTextContent(/would touch about 318 records/);
  await userEvent.click(screen.getByRole('button', { name: 'Start the real run' }));
  expect(await screen.findByText('Real run started.')).toBeInTheDocument();
});

test('a template card drafts that template, and Back returns', async () => {
  saveDraft({ step: 1, datasetId: 'olist_orders' });
  renderApp('/programs/new');
  expect(screen.getByText('You are back where you left off.')).toBeInTheDocument();
  const cards = await screen.findByRole('list', { name: 'Ready-made programs' });
  await userEvent.click(within(cards).getByRole('button', { name: /Catalog fill/ }));
  expect(screen.getByLabelText('Your goal in one sentence')).toBeDisabled();
  await next();
  expect(await screen.findByText(/Every stock code/)).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Back' }));
  expect(screen.getByRole('progressbar', { name: 'Step 2 of 6' })).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Start over' }));
  expect(screen.getByRole('progressbar', { name: 'Step 1 of 6' })).toBeInTheDocument();
});

test('a person who is not an approver is told who can start', async () => {
  state.actions['catalog-fill'] = { ask: { channels: {}, approvers: ['ana@example.com'], updatedAt: '2026-12-10T09:00:00Z' } };
  saveDraft({ step: 5, datasetId: 'online_retail', programId: 'catalog-fill', specYaml: state.programs['catalog-fill'].specYaml });
  renderApp('/programs/new');
  expect(await screen.findByText(/Only ana@example.com can start the first real run/)).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Start a real run' })).not.toBeInTheDocument();
});

test('save errors show in plain words', async () => {
  server.use(http.post(`${API}/programs`, () => HttpResponse.json({ code: 'invalid_program', message: 'invalid program', details: [{ path: 'holdout', message: 'holdout must be from 0.05 to 0.5' }] }, { status: 400 })));
  saveDraft({ step: 2, datasetId: 'online_retail', specYaml: state.programs['catalog-fill'].specYaml, gapsSql: '' });
  renderApp('/programs/new');
  await next();
  expect(await screen.findByRole('alert')).toHaveTextContent('invalid program. holdout must be from 0.05 to 0.5');
});

test('with no app installed the goal step points to Apps', async () => {
  state.apps.installs = {};
  saveDraft({ step: 1, datasetId: 'online_retail' });
  renderApp('/programs/new');
  expect(await screen.findByRole('link', { name: 'Find them in Apps.' })).toHaveAttribute('href', '/apps');
});

test('draft storage and helpers', () => {
  const store = new Map<string, string>();
  const fake = { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, v), removeItem: (k: string) => void store.delete(k) };
  expect(loadDraft(fake)).toEqual({ step: 0 });
  saveDraft({ step: 3, programId: 'p' }, fake);
  expect(loadDraft(fake)).toEqual({ step: 3, programId: 'p' });
  store.set(DRAFT_KEY, '{"x":1}');
  expect(loadDraft(fake)).toEqual({ step: 0 });
  clearDraft(fake);
  expect(store.size).toBe(0);
  expect(readNotes({ problems: [{ message: 'a' }], warnings: [{ message: 'b' }] })).toEqual(['a', 'b']);
  expect(readNotes(undefined)).toEqual([]);
  expect(describeMissing({})).toBe('A record that misses its goal');
  expect(describeLimits({})).toBe('None');
});
