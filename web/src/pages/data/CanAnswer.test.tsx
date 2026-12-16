import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { answerLink, capitalise, describePack } from './canAnswerWords';
import { hidePages } from './DataHomeLayout';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

test('a bank family confirms its pack, then the summary answers first and hides product pages', async () => {
  const { container } = renderApp('/data/paysim');
  const pack = await screen.findByRole('region', { name: 'Role pack' });
  expect(pack).toHaveTextContent('This looks like Bank data: 11 of 11 columns match the bank pack.');
  expect(screen.getByRole('region', { name: 'What stands out' })).toHaveTextContent('Fraud is 2.5x higher for cash withdrawal');
  expect(screen.queryByRole('link', { name: 'See products' })).not.toBeInTheDocument();
  const nav = screen.getByRole('navigation', { name: 'Data sections' });
  expect(within(nav).queryByRole('link', { name: /^Products/ })).not.toBeInTheDocument();
  await userEvent.click(within(pack).getByRole('button', { name: 'Use the Bank pack' }));
  const answers = await screen.findByRole('region', { name: 'What your data can answer' });
  expect(within(answers).getByText('The transaction is fraud').closest('li')).toHaveTextContent('Can learn57 of 5,000 transactions are fraud (1.1%)');
  expect(within(answers).getByRole('link', { name: 'Install the Fraud check app' })).toHaveAttribute('href', '/apps/fraud-check');
  expect(within(answers).queryByText(/Each account has 1 transaction/)).not.toBeInTheDocument();
  expect(within(answers).getByRole('link', { name: 'See them under Actions' })).toHaveAttribute('href', '/data/paysim/actions#can-answer');
  expect(await screen.findByRole('region', { name: 'Role pack' })).toHaveTextContent('CEAP reads this data with the Bank pack');
  expect(within(screen.getByRole('region', { name: 'Role pack' })).getByRole('link', { name: 'See the outcomes the Bank pack adds' })).toHaveAttribute('href', '/data/paysim/brain');
  expect(within(screen.getByRole('region', { name: 'Suggested actions' })).getByText('Hold risky cash withdrawals: install Fraud check')).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('the words helpers name packs, links and pages', () => {
  expect(describePack('bank@1.0.0')).toBe('Bank');
  expect(capitalise('')).toBe('');
  expect(answerLink({ name: 'x', pack: 'bank@1.0.0', label: 'x', entity: 'x', state: 'missing', reason: 'r', next: 'n', app: 'fraud-check' })).toBeUndefined();
  const sections = [{ path: 'products', label: 'Products' }, { path: 'customers', label: 'Customers' }, { path: '', label: 'Summary' }];
  expect(hidePages(sections).map((s) => s.label)).toEqual(['Summary']);
  expect(hidePages(sections, { products: true, customers: true }).map((s) => s.label)).toEqual(['Products', 'Customers', 'Summary']);
  expect(hidePages(sections, { products: false, customers: true }).map((s) => s.label)).toEqual(['Customers', 'Summary']);
});
