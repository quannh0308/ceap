import { fireEvent, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../demo/handlers';
import { API, renderApp, server, useMockServer } from '../test/render';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API)));

async function draftCatalogFill() {
  renderApp('/programs/new');
  await userEvent.type(screen.getByLabelText('Dataset id'), 'online_retail');
  await screen.findByRole('option', { name: 'catalog-fill' });
  await userEvent.selectOptions(screen.getByLabelText('Template'), 'catalog-fill');
  await userEvent.click(screen.getByRole('button', { name: 'Draft the program' }));
  return (await screen.findByLabelText('program.yaml')) as HTMLTextAreaElement;
}

test('lists programs from GET /programs', async () => {
  renderApp('/programs');
  expect(await screen.findByText('catalog-fill', { selector: 'th' })).toBeInTheDocument();
  expect(within(screen.getByRole('main')).getAllByRole('link', { name: 'Preview' })[0]).toHaveAttribute('href', '/programs/catalog-fill/preview');
  expect(screen.getByRole('heading', { name: 'Stage 4: Set a goal' })).toBeInTheDocument();
  expect(screen.getByText(/A goal is a program: one YAML file/)).toBeInTheDocument();
  expect(await screen.findByText(/^Every stock code should have a description; fill it from matching rows when confident/)).toBeInTheDocument();
});

test('hides smoke test programs until Show test data is ticked', async () => {
  server.use(http.get(`${API}/programs`, () => HttpResponse.json({ items: [
    { id: 'catalog-fill', version: 1, dataset: 'online_retail' },
    { id: 'smoke-catalog-fill', version: 1, dataset: 'smoke_retail' },
  ] })));
  renderApp('/programs');
  expect(await screen.findByText('catalog-fill', { selector: 'th' })).toBeInTheDocument();
  expect(screen.queryByText('smoke-catalog-fill', { selector: 'th' })).toBeNull();
  await userEvent.click(screen.getByLabelText(/Show test data/));
  expect(screen.getByText('smoke-catalog-fill', { selector: 'th' })).toBeInTheDocument();
});

test('a template draft shows the form and the YAML side by side', async () => {
  const yaml = await draftCatalogFill();
  expect(yaml.value).toContain('program: catalog-fill');
  expect(screen.getByText(/A goal is a program/)).toBeInTheDocument();
  expect(screen.getByRole('note')).toHaveTextContent('In plain words: Every stock code should have a description');
  expect(screen.getByLabelText('Program')).toHaveValue('catalog-fill');
  expect(screen.getByLabelText('asks_per_owner_per_day')).toHaveValue(20);
  expect(screen.getByText(/select/i, { selector: 'pre' })).toBeInTheDocument();
});

test('a goal draft calls POST /programs/draft with the goal', async () => {
  let sent: Record<string, unknown> = {};
  server.use(http.post(`${API}/programs/draft`, async ({ request }) => {
    sent = (await request.json()) as Record<string, unknown>;
    return HttpResponse.json({ specYaml: 'program: review-request\ndataset: olist_orders\n', gapsSql: 'select 1', problems: [], warnings: [] });
  }));
  renderApp('/programs/new');
  await userEvent.type(screen.getByLabelText('Dataset id'), 'olist_orders');
  await userEvent.type(screen.getByLabelText('Goal'), 'ask buyers for a review');
  await userEvent.click(screen.getByRole('button', { name: 'Draft the program' }));
  expect(await screen.findByLabelText('Program')).toHaveValue('review-request');
  expect(sent).toEqual({ datasetId: 'olist_orders', goal: 'ask buyers for a review' });
});

test('editing the form updates the YAML and the other way round', async () => {
  const yaml = await draftCatalogFill();
  fireEvent.change(screen.getByLabelText(/^Holdout/), { target: { value: '0.2' } });
  expect(yaml.value).toContain('holdout: 0.2');
  fireEvent.change(screen.getByLabelText('asks_per_owner_per_day'), { target: { value: '7' } });
  expect(yaml.value).toContain('asks_per_owner_per_day: 7');
  fireEvent.change(yaml, { target: { value: 'program: renamed\ndataset: online_retail\n' } });
  expect(screen.getByLabelText('Program')).toHaveValue('renamed');
});

test('bad YAML keeps the last valid form and shows the problem', async () => {
  const yaml = await draftCatalogFill();
  fireEvent.change(yaml, { target: { value: 'program: [' } });
  expect(screen.getByLabelText('Program')).toHaveValue('catalog-fill');
  expect(screen.getByRole('alert')).toBeInTheDocument();
});

test('saves with POST /programs and links to the preview', async () => {
  await draftCatalogFill();
  await userEvent.click(screen.getByRole('button', { name: 'Save the program' }));
  expect(await screen.findByRole('status')).toHaveTextContent('Saved catalog-fill version 2');
});

test('shows each validation problem next to its field', async () => {
  const yaml = await draftCatalogFill();
  fireEvent.change(screen.getByLabelText(/^Holdout/), { target: { value: '0.9' } });
  await userEvent.click(screen.getByRole('button', { name: 'Save the program' }));
  const holdout = screen.getByLabelText(/^Holdout/).closest('label') as HTMLElement;
  expect(await screen.findByText('holdout must be from 0.05 to 0.5')).toBeInTheDocument();
  expect(holdout).toHaveTextContent('holdout must be from 0.05 to 0.5');
  expect(yaml.value).toContain('holdout: 0.9');
});

test('problems on other paths show in a list, and plain errors as an alert', async () => {
  server.use(http.post(`${API}/programs`, () => HttpResponse.json({ code: 'invalid_program', message: 'x', details: [{ path: 'actions[1].channel', message: 'unknown channel' }] }, { status: 400 })));
  await draftCatalogFill();
  await userEvent.click(screen.getByRole('button', { name: 'Save the program' }));
  expect(await screen.findByRole('list', { name: 'Other problems' })).toHaveTextContent('actions[1].channel: unknown channel');
  server.use(http.post(`${API}/programs`, () => HttpResponse.json({ code: 'job_not_allowed', message: 'job not allowed', details: [] }, { status: 422 })));
  await userEvent.click(screen.getByRole('button', { name: 'Save the program' }));
  expect(await screen.findByText('job not allowed')).toBeInTheDocument();
});
