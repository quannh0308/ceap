import { render, screen, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../demo/handlers';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { InputKinds, inputKindWords, KINDS_NOT_RECORDED } from './DatasetColumns';
import type { ColumnProfile } from './schemaForm';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API)));

test('Compute shows the owner budget and each quota with what to ask for when it is short', async () => {
  server.use(http.get(`${API}/settings/compute`, () => HttpResponse.json({ computeUsd: 150, quotas: [
    { code: 'L-1', name: 'ml.g5.xlarge for training job usage', value: 0, needed: 1, ask: 'Ask for 1 ml.g5.xlarge training instance' },
    { code: 'L-2', name: 'ml.m5.xlarge for transform job usage', value: 4, needed: 1 },
  ] })));
  const { container } = renderApp('/settings/compute');
  expect(await screen.findByText(/set the stage compute budget to \$150\.00/)).toBeInTheDocument();
  expect(screen.getByText(/1 of 2 quotas are below what CEAP needs/)).toBeInTheDocument();
  const table = screen.getByRole('table', { name: 'Service quotas CEAP needs' });
  expect(within(table).getByText('Ask for 1 ml.g5.xlarge training instance')).toBeInTheDocument();
  expect(within(table).getByText('Enough')).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('with no budget set, Compute says no SageMaker or Bedrock batch task starts and the quotas are not read yet', async () => {
  server.use(http.get(`${API}/settings/compute`, () => HttpResponse.json({ quotas: [] })));
  renderApp('/settings/compute');
  expect(await screen.findByText(/No compute budget is set, so CEAP starts no SageMaker training/)).toBeInTheDocument();
  expect(screen.getByText(/CEAP has not read the quotas yet/)).toBeInTheDocument();
});

const col = (name: string, inputKind?: string, inputKindWhy?: string) =>
  ({ name, type: 'string', rowCount: 10, nullCount: 0, nonNullCount: 10, distinctCount: 10, min: null, max: null, mean: null, topValues: [], masked: false, inputKind, inputKindWhy }) as ColumnProfile;

test('the Columns tab names the columns read as text, images or video and counts the rest as table values', () => {
  render(<InputKinds columns={[col('body', 'text', 'long values with many words'), col('photo', 'image'), col('id', 'tabular'), col('fare', 'tabular')]} />);
  expect(screen.getByText('CEAP found 2 columns that hold more than table values, and reads the other 2 as table values.')).toBeInTheDocument();
  expect(screen.getByText(/Free text, long values with many words/)).toBeInTheDocument();
  expect(screen.getByText(/Images/)).toBeInTheDocument();
});

test('a profile with no input kinds says not recorded and why, no profile shows nothing, and an all-tabular one says so', () => {
  expect(render(<InputKinds columns={[]} />).container).toBeEmptyDOMElement();
  render(<InputKinds columns={[col('a'), col('b')]} />);
  expect(screen.getByText(KINDS_NOT_RECORDED)).toBeInTheDocument();
  render(<InputKinds columns={[col('a', 'tabular')]} />);
  expect(screen.getByText('CEAP reads the one column as table values; none holds free text, images or video.')).toBeInTheDocument();
  expect(inputKindWords(col('v', 'video'))).toBe('Video');
  expect(inputKindWords(col('v'))).toBe('Not read yet');
});
