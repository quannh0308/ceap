import type { Finding } from '../DatasetStory';
import type { QualityIssue } from './homeQueries';
import { listOtherFixes } from './Quality';
import { meansNone } from './Readings';

const finding = (column: string, template?: string): Finding => ({
  checkId: `not_empty:${column}`, kind: 'not_empty', column, explain: `${column} is empty`, source: 'built_in', failing: 10, share: 0.1, examples: [],
  fit: template ? { kind: 'fix', label: 'Ask', reason: 'ask', template } : undefined,
} as Finding);

const issue = (dataset: string, column: string, actionId?: string): QualityIssue => ({
  id: `empty:${dataset}:${column}`, label: column, dataset, column, count: 10, unit: 'orders', share: 0.1, fixBy: 'source', actionId,
});

test('a finding gets its own fix only when no issue with an action covers its column', () => {
  const issues = [issue('orders', 'delivered_at', 'request-orders'), issue('orders', 'approved_at')];
  const findings = [[finding('delivered_at', 'catalog-fill'), finding('approved_at', 'catalog-fill'), finding('note')]];
  expect(listOtherFixes(issues, findings, ['orders']).map((f) => f.finding.column)).toEqual(['approved_at']);
});

test('a column whose emptiness means none gets no fix', () => {
  const findings = [[finding('approved_at', 'catalog-fill'), finding('errors', 'catalog-fill')]];
  expect(listOtherFixes([], findings, ['orders'], ['orders:errors']).map((f) => f.finding.column)).toEqual(['approved_at']);
  expect(meansNone({ dataset: 'h', column: 'errors', reason: 'r', state: 'proposed', empty: 1, named: true })).toBe(true);
  expect(meansNone({ dataset: 'e', column: 'stolen_at', reason: 'r', state: 'proposed', empty: 1, named: false })).toBe(false);
  expect(meansNone({ dataset: 'e', column: 'stolen_at', reason: 'r', state: 'confirmed', empty: 1 })).toBe(true);
});
