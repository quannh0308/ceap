import { render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { ReactNode } from 'react';
import { MemoryRouter } from 'react-router-dom';
import { nameCase } from '../../lib/words';
import { plainWords } from '../../lib/plainWords';
import { addSameSource } from '../work/GoTo';
import { healthLink } from '../work/ModelsPage';
import { describeNext } from '../work/flowWords';
import { GuidanceDetail } from './BusinessActions';
import { countTally, TestCopyNote } from './DataHomeLayout';
import { PeakDetail } from './ModelPlans';
import { BusinessPointer, TallyLine } from './Proposals';
import { describeRun } from './Understood';
import { IssueFix, pickChore } from './Summary';
import { StateChip } from './ActionStart';
import { goalTitle } from '../../lib/sentences';
import { describeVersion, dropControls } from './writtenBriefWords';

vi.mock('../../api/context', () => ({ useApi: () => ({}) }));

function withQueries(node: ReactNode) {
  return <QueryClientProvider client={new QueryClient()}>{node}</QueryClientProvider>;
}

const tally = { accepted: 1, testing: 0, waiting: 0, example: 3, person: 4, running: 0, blocked: 0, text: '5 actions: 1 accepted, 4 wait for a person.' };

test('the Actions badge counts every action of the one tally, and says what runs first', () => {
  expect(countTally(tally)).toBe('5');
  expect(countTally({ ...tally, running: 2 })).toBe('2 running');
  expect(countTally({ ...tally, accepted: 0, person: 0, example: 0 })).toBeUndefined();
});

test('the tally sentence shows, and a page with no goal names the business actions CEAP made from the data', () => {
  render(<MemoryRouter><TallyLine text={tally.text} /><BusinessPointer id="nyc_yellow" business={[{ id: 'move', title: 'Send "busy here now" by zone and hour to dispatch' }] as never} /></MemoryRouter>);
  expect(screen.getByText(tally.text)).toBeInTheDocument();
  expect(screen.queryByText('CEAP has no goal to propose for this data yet.')).not.toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'Send "busy here now" by zone and hour to dispatch' })).toHaveAttribute('href', '/data/nyc_yellow/actions?why=move');
});

test('with no business action either, the page still says there is no goal', () => {
  render(<MemoryRouter><BusinessPointer id="x" business={[]} /></MemoryRouter>);
  expect(screen.getByText('CEAP has no goal to propose for this data yet.')).toBeInTheDocument();
});

const plan = {
  message: 'Busy here now.', schedule: 'once a day', hours: '', share: 0.5, seed: '', from: '2016-08-08', to: '2016-12-25', pairs: [],
  power: { weeks: 8, pairs: 15, sdPct: 2.1, mdePct: 1.8, targetPct: 5, duration: 4, needWeeks: 4, passed: true, text: '' },
  newData: '', sql: '', numbers: {}, text: '',
};

test('the Start the test button shows on live data and hides once the data stopped', () => {
  const { unmount } = render(withQueries(<GuidanceDetail plan={plan as never} id="nyc_yellow" />));
  expect(screen.getByRole('button', { name: 'Start the test' })).toBeInTheDocument();
  unmount();
  render(withQueries(<GuidanceDetail plan={plan as never} id="nyc_yellow" stopped />));
  expect(screen.queryByRole('button', { name: 'Start the test' })).not.toBeInTheDocument();
});

test('a refused plan has no Start the test button', () => {
  render(withQueries(<GuidanceDetail plan={{ ...plan, refused: 'No test can start: the data stopped on 31 Dec 2016.' } as never} id="nyc_yellow" />));
  expect(screen.queryByRole('button', { name: 'Start the test' })).not.toBeInTheDocument();
});

test('peak push hours read in New York time, the clock of the TLC pickup times', () => {
  const peak = { audience: { rides: 366, low: 300, high: 427, label: 'rides expected, not people reached' }, leadMinutes: 45, feePolicy: false, measure: '', waits: '', stop: '',
    slots: [{ zone: '43', name: 'Central Park', at: '2017-01-03T16:00:00Z', sendAt: '2017-01-03T15:15:00Z', rides: 366, heldName: 'Flatiron', text: '' }] };
  render(<PeakDetail plan={peak as never} />);
  expect(screen.getByRole('columnheader', { name: 'Peak hour (New York time)' })).toBeInTheDocument();
  expect(screen.getByRole('columnheader', { name: 'Push at (New York time)' })).toBeInTheDocument();
  expect(screen.queryByText(/UTC/)).not.toBeInTheDocument();
  expect(screen.getByText('15:15')).toBeInTheDocument();
});

test('a model of a dataset outcome opens its What CEAP learned page until a health check ran', () => {
  const row = (health: object, path = 'learned') => ({ path, link: '/data/card_history/brain', health: { state: 'attention', reason: '', ...health } }) as never;
  expect(healthLink(row({ link: '/models/label-card_history-is_fraud@card_history/health' }))).toBe('/data/card_history/brain');
  expect(healthLink(row({}))).toBe('/data/card_history/brain');
  expect(healthLink(row({ link: '/models/repurchase@olist/health', dataVersion: 108 }))).toBe('/models/repurchase@olist/health');
  expect(healthLink(row({ link: '/models/response-propensity/health' }, 'program'))).toBe('/models/response-propensity/health');
});

test('family names and owner text spell known short names, raw codes and table.column names in words', () => {
  expect(nameCase('Ibm Telco Churn')).toBe('IBM Telco Churn');
  expect(nameCase('Hdfs 1b')).toBe('HDFS 1b');
  expect(nameCase('Tlc Slice')).toBe('TLC Slice');
  expect(plainWords('Written for Ibm Telco Churn')).toBe('Written for IBM Telco Churn');
  expect(plainWords('How many CASH_OUT transactions')).toBe('How many cash-out transactions');
  expect(plainWords('names each customer by name orig')).toBe('names each customer by sender account');
  expect(plainWords('nyc_yellow.congestion_surcharge is empty')).toBe('congestion surcharge is empty');
  expect(plainWords('Rule: the label rate by pu_location_id')).toBe('Rule: the label rate by pickup zone');
});

test('run times say UTC once and keep a day name capitalised', () => {
  expect(describeNext({ nextRun: '2026-12-21T03:00:00Z' } as never)).not.toMatch(/UTC UTC/);
  expect(describeRun({ auto: true, trigger: 'Every Monday', next: 'Mon 21 Dec 03:00 UTC' } as never)).toContain('next: Mon 21 Dec');
  expect(describeRun({ auto: true, trigger: 'Inside the load', next: 'After the next load' } as never)).toContain('next: after the next load');
});

test('a search hit on one load of a source finds the other loads of it', () => {
  const hits = addSameSource([{ kind: 'dataset', id: 'hdfs_logs', label: 'hdfs_logs', to: '/data/hdfs_logs' }], ['hdfs_logs', 'hdfs_1b', 'card_history']);
  expect(hits.map((h) => h.id)).toEqual(['hdfs_logs', 'hdfs_1b']);
});

test('a test copy says so on its pages', () => {
  render(<MemoryRouter><TestCopyNote id="cube_taxi_probe" /><TestCopyNote id="tlc_slice" /><TestCopyNote id="nyc_yellow" /></MemoryRouter>);
  expect(screen.getAllByText(/This is a test copy/)).toHaveLength(1);
});

test('the brief text reads in words: family names spelled right and bank codes translated', () => {
  expect(dropControls('CEAP analysed Ibm Telco Churn: type VYDAJ is 60.1% of rows. More')).toBe('CEAP analysed IBM Telco Churn: type money out is 60.1% of rows.');
  expect(describeVersion({ version: 'Written for Tlc Slice version 2.' } as never, '')).toBe('Written for TLC Slice version 2.');
});

test('the Summary chore is the one that fixes the top issue, and blanks by design ask for no fix', () => {
  const home = { actions: [{ id: 'status-columns' }, { id: 'request-k_symbol' }] } as never;
  expect(pickChore(home, { actionId: 'request-k_symbol' } as never)).toEqual({ id: 'request-k_symbol' });
  expect(pickChore(home, undefined)).toEqual({ id: 'status-columns' });
  render(<IssueFix issue={{ expected: 'Empty when operation is VKLAD, as expected.', fixBy: 'source' } as never} noContact={false} />);
  expect(screen.getByText('No fix needed')).toBeInTheDocument();
});

test('a learn action stopped by a failed model reads as Stopped', () => {
  render(<StateChip action={{ state: 'blocked', blocked: 'Stopped: the model failed its checks.' } as never} />);
  expect(screen.getByText('Stopped')).toBeInTheDocument();
});

test('a program spec with its own title is named by it', () => {
  expect(goalTitle({ title: 'Warn riders before forecast traffic peaks', success: 'x' })).toBe('Warn riders before forecast traffic peaks');
});
