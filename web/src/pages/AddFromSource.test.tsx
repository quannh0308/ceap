import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

test('add data offers an upload, an S3 prefix and a URL', async () => {
  const { container } = renderApp('/data/new');
  const tabs = within(await screen.findByRole('tablist', { name: 'Ways to add data' })).getAllByRole('tab');
  expect(tabs.map((t) => t.textContent)).toEqual(['Upload', 'From S3', 'From a URL']);
  await userEvent.click(tabs[1]);
  expect(await screen.findByRole('form', { name: 'Register an S3 source' })).toBeInTheDocument();
  expect(screen.getByText(/nothing passes through your computer/)).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('an S3 import registers, checks, estimates and starts the copy', async () => {
  renderApp('/data/new?tab=s3');
  const form = await screen.findByRole('form', { name: 'Register an S3 source' });
  await userEvent.type(within(form).getByLabelText('Source name'), 'noaa');
  await userEvent.type(within(form).getByLabelText('Bucket'), 'noaa-ghcn-pds');
  await userEvent.type(within(form).getByLabelText('Prefix'), 'csv/by_year/');
  await userEvent.click(within(form).getByRole('button', { name: 'Register the source' }));
  await userEvent.click(await screen.findByRole('button', { name: 'Check access' }));
  expect(await screen.findByText('The copier can read csv/by_year/1800.csv.')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'List and estimate' }));
  const estimate = await screen.findByLabelText('Estimate');
  expect(estimate).toHaveTextContent('10 files, 703K bytes, under 0.01 USD to copy and keep for 8 days.');
  await userEvent.click(within(estimate).getByRole('button', { name: 'Start the copy' }));
  expect(await screen.findByText('The data is ready. Next, check what each column means.')).toBeInTheDocument();
});

test('a company bucket shows the policy to paste', async () => {
  renderApp('/data/new?tab=s3');
  const form = await screen.findByRole('form', { name: 'Register an S3 source' });
  await userEvent.type(within(form).getByLabelText('Source name'), 'acme');
  await userEvent.type(within(form).getByLabelText('Bucket'), 'acme-data');
  await userEvent.selectOptions(within(form).getByLabelText('Access'), 'bucket-policy');
  await userEvent.type(within(form).getByLabelText('Account that owns the bucket'), '111122223333');
  await userEvent.click(within(form).getByRole('button', { name: 'Register the source' }));
  expect(await screen.findByLabelText('Bucket policy to paste')).toHaveTextContent('ceap-demo-copier');
  expect(screen.getByText('Not checked yet. The check lists one key and reads one object as the copier.')).toBeInTheDocument();
});

test('a URL import registers one file', async () => {
  renderApp('/data/new?tab=url');
  const form = await screen.findByRole('form', { name: 'Register a URL source' });
  await userEvent.type(within(form).getByLabelText('Source name'), 'tlc_2024_01');
  await userEvent.type(within(form).getByLabelText('URL of one .csv, .csv.gz or .parquet file'), 'https://example.com/trip-data/2024-01.parquet');
  await userEvent.click(within(form).getByRole('button', { name: 'Register the source' }));
  await userEvent.click(await screen.findByRole('button', { name: 'Check access' }));
  await userEvent.click(await screen.findByRole('button', { name: 'List and estimate' }));
  expect(await screen.findByLabelText('Estimate')).toHaveTextContent('1 files');
});
