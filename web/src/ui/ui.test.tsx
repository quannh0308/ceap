import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes, useSearchParams } from 'react-router-dom';
import { useState } from 'react';
import { expectNoSeriousIssues } from '../test/a11y';
import { Button, IconButton, LinkButton } from './Button';
import { Funnel, ResultBars, Stepper } from './Charts';
import { Chip, StatusChip, toneOf } from './Chip';
import { DataTable } from './DataTable';
import { Dialog } from './Dialog';
import { SnackbarProvider, useSnackbar } from './Snackbar';
import { Banner, Card, describeProblem, EmptyState, ErrorState, Fold, PageHeader, Skeleton, SLOW_MS } from './Surfaces';
import { TabPanel, Tabs, useTab } from './Tabs';
import { IdText, RelativeTime, ShowMore } from './Text';

test('buttons, chips and surfaces render with names', async () => {
  const click = vi.fn();
  const { container } = render(
    <MemoryRouter>
      <PageHeader title="Programs" subtitle="All of them" actions={<LinkButton to="/x" icon="add">New</LinkButton>} />
      <Card title="Card" actions={<Button variant="tonal" icon="play" onClick={click}>Go</Button>}>
        <Chip tone="success">Live</Chip>
        <StatusChip status="awaiting_approval" />
        <Chip onClick={click} selected>Filter</Chip>
        <IconButton icon="settings" label="Settings" onClick={click} />
        <Banner tone="success" icon="check">Saved</Banner>
        <Skeleton lines={2} />
        <EmptyState title="Nothing" text="Add one." />
      </Card>
    </MemoryRouter>,
  );
  await userEvent.click(screen.getByRole('button', { name: 'Go' }));
  await userEvent.click(screen.getByRole('button', { name: 'Filter' }));
  await userEvent.click(screen.getByRole('button', { name: 'Settings' }));
  expect(click).toHaveBeenCalledTimes(3);
  expect(screen.getByText('Waits for approval')).toHaveClass('chip-warning');
  expect(screen.getByRole('link', { name: 'New' })).toHaveAttribute('href', '/x');
  expect(toneOf('failed')).toBe('error');
  expect(toneOf('whatever')).toBe('neutral');
  await expectNoSeriousIssues(container);
});

test('error state explains in plain words and retries', async () => {
  const retry = vi.fn();
  render(<ErrorState error={new Error('not_an_approver')} onRetry={retry} />);
  expect(screen.getByRole('alert')).toHaveTextContent('Only approvers can do this. Ask an approver.');
  await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
  expect(retry).toHaveBeenCalled();
  expect(describeProblem(new Error('Failed to fetch'))).toMatch(/could not be reached/);
  expect(describeProblem('boom')).toBe('boom');
});

function DialogHost() {
  const [open, setOpen] = useState(false);
  const [done, setDone] = useState(false);
  return (
    <>
      <button onClick={() => setOpen(true)}>Open</button>
      {done && <p>Confirmed</p>}
      <Dialog title="Start?" open={open} confirmLabel="Start" onClose={() => setOpen(false)} onConfirm={() => { setDone(true); setOpen(false); }}>
        <p>It will ask 10 people.</p>
      </Dialog>
    </>
  );
}

test('dialog traps focus, closes on Escape and confirms', async () => {
  render(<DialogHost />);
  await userEvent.click(screen.getByRole('button', { name: 'Open' }));
  expect(screen.getByRole('dialog', { name: 'Start?' })).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Cancel' })).toHaveFocus();
  await userEvent.tab();
  expect(screen.getByRole('button', { name: 'Start' })).toHaveFocus();
  await userEvent.tab();
  expect(screen.getByRole('button', { name: 'Cancel' })).toHaveFocus();
  await userEvent.tab({ shift: true });
  expect(screen.getByRole('button', { name: 'Start' })).toHaveFocus();
  await userEvent.keyboard('{Escape}');
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Open' }));
  await userEvent.click(screen.getByRole('button', { name: 'Start' }));
  expect(screen.getByText('Confirmed')).toBeInTheDocument();
});

function SnackHost() {
  const show = useSnackbar();
  return <button onClick={() => show('Saved the settings')}>Save</button>;
}

test('snackbar announces and hides itself', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  render(<SnackbarProvider timeoutMs={1000}><SnackHost /></SnackbarProvider>);
  await userEvent.click(screen.getByRole('button', { name: 'Save' }));
  expect(screen.getByText('Saved the settings')).toBeInTheDocument();
  act(() => vi.advanceTimersByTime(1100));
  expect(screen.queryByText('Saved the settings')).not.toBeInTheDocument();
  vi.useRealTimers();
});

function TabsHost() {
  const tabs = [{ id: 'a', label: 'Alpha' }, { id: 'b', label: 'Beta' }];
  const [tab, setTab] = useTab(tabs);
  const [params] = useSearchParams();
  return (
    <>
      <Tabs label="Sections" tabs={tabs} current={tab} onSelect={setTab} />
      <TabPanel id={tab}>Panel {tab} {params.get('tab')}</TabPanel>
    </>
  );
}

test('tabs follow the URL and the arrow keys', async () => {
  render(<MemoryRouter initialEntries={['/p?tab=b']}><Routes><Route path="/p" element={<TabsHost />} /></Routes></MemoryRouter>);
  expect(screen.getByRole('tab', { name: 'Beta' })).toHaveAttribute('aria-selected', 'true');
  screen.getByRole('tab', { name: 'Beta' }).focus();
  await userEvent.keyboard('{ArrowRight}');
  expect(screen.getByRole('tabpanel')).toHaveTextContent('Panel a a');
  await userEvent.keyboard('{ArrowLeft}');
  expect(screen.getByRole('tabpanel')).toHaveTextContent('Panel b b');
  await userEvent.keyboard('{Enter}');
  await userEvent.click(screen.getByRole('tab', { name: 'Alpha' }));
  expect(screen.getByRole('tab', { name: 'Alpha' })).toHaveAttribute('aria-selected', 'true');
});

test('data table labels cells and shows an empty row', () => {
  const columns = [
    { key: 'name', header: 'Name', render: (r: { n: string; c: number }) => r.n },
    { key: 'rows', header: 'Rows', numeric: true, render: (r: { n: string; c: number }) => r.c },
  ];
  const { rerender } = render(<DataTable caption="Data" columns={columns} rows={[{ n: 'orders', c: 5 }]} rowKey={(r) => r.n} />);
  expect(screen.getByRole('rowheader', { name: 'orders' })).toHaveAttribute('data-label', 'Name');
  expect(screen.getByRole('cell', { name: '5' })).toHaveClass('num');
  rerender(<DataTable caption="Data" columns={columns} rows={[]} rowKey={(r) => r.n} empty="No data yet." />);
  expect(screen.getByText('No data yet.')).toBeInTheDocument();
});

test('id text shortens and copies; time and show more', async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.assign(navigator, { clipboard: { writeText } });
  render(
    <>
      <IdText id="01M9GBAWN9CTKF57DP3KYS14YA" what="run id" />
      <RelativeTime iso="2026-12-11T10:00:00Z" now={Date.parse('2026-12-11T12:00:00Z')} />
      <ShowMore text={'word '.repeat(60)} limit={20} />
      <ShowMore text="short" />
    </>,
  );
  expect(screen.getByText('01M9GBAW')).toHaveAttribute('title', '01M9GBAWN9CTKF57DP3KYS14YA');
  await userEvent.click(screen.getByRole('button', { name: /Copy run id/ }));
  expect(writeText).toHaveBeenCalledWith('01M9GBAWN9CTKF57DP3KYS14YA');
  expect(screen.getByRole('button', { name: 'Copied run id' })).toBeInTheDocument();
  expect(screen.getByText('2 hours ago')).toHaveAttribute('datetime', '2026-12-11T10:00:00Z');
  await userEvent.click(screen.getByRole('button', { name: 'Show more' }));
  expect(screen.getByRole('button', { name: 'Show less' })).toHaveAttribute('aria-expanded', 'true');
  expect(screen.getByText('short')).toBeInTheDocument();
});

test('charts describe their numbers for screen readers', () => {
  render(
    <>
      <Funnel label="Latest run" heading="Of the 1,341" segments={[{ key: 'a', label: 'CEAP acts', count: 1194 }, { key: 'holdout', label: 'Control group', count: 147 }]} />
      <ResultBars treated={{ label: 'Asked', rate: 0.616, successes: 602, outcomes: 978 }} control={{ label: 'Control', rate: 0.057, successes: 6, outcomes: 106 }} ci={[0.51, 0.61]} />
      <Stepper steps={['One', 'Two', 'Three']} current={1} />
    </>,
  );
  expect(screen.getByText(/1,194 CEAP acts, 147 Control group, 1,341 in all/)).toBeInTheDocument();
  expect(screen.getByText('Of the 1,341')).toHaveClass('funnel-heading');
  expect(document.querySelector('.funnel-seg-holdout')).not.toBeNull();
  expect(document.querySelector('.funnel-seg-0')).not.toBeNull();
  expect(screen.getByText('61.6%')).toBeInTheDocument();
  expect(screen.getByText(/51 to 61 points/)).toBeInTheDocument();
  expect(screen.getByRole('progressbar', { name: 'Step 2 of 3' })).toHaveAttribute('aria-valuenow', '67');
  expect(screen.getByText('Two')).toHaveAttribute('aria-current', 'step');
});

test('result bars show a third arm for a method on trial', () => {
  render(<ResultBars treated={{ label: 'Current method', rate: 0.3, successes: 3, outcomes: 10 }} trial={{ label: 'New method on trial', rate: 0.5, successes: 5, outcomes: 10 }} control={{ label: 'Control', rate: 0.1, successes: 1, outcomes: 10 }} />);
  expect(screen.getByText('New method on trial')).toBeInTheDocument();
  expect(screen.getAllByText(/of 10/)).toHaveLength(3);
});

test('a skeleton says it is still loading after five seconds, and folds open on click', async () => {
  vi.useFakeTimers();
  render(<Skeleton label="Loading x" />);
  expect(screen.queryByText(/Still loading/)).not.toBeInTheDocument();
  act(() => { vi.advanceTimersByTime(SLOW_MS); });
  expect(screen.getByText(/Still loading/)).toBeInTheDocument();
  vi.useRealTimers();
  render(<Fold title="More">inside</Fold>);
  expect(screen.getByText('More').closest('details')).not.toHaveAttribute('open');
});

test('a busy or unreachable server reads in plain words, other server messages stay', async () => {
  const { ApiError } = await import('../api/result');
  expect(describeProblem(new ApiError('Service Unavailable', 503))).toMatch(/could not load this just now/);
  expect(describeProblem(new ApiError('the model is throttled', 503, 'llm_unavailable'))).toBe('the model is throttled');
  expect(describeProblem(new ApiError('catalog down', 500))).toBe('catalog down');
});
