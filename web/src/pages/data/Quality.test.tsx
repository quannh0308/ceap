import type { Finding } from '../DatasetStory';
import type { QualityIssue } from './homeQueries';
import { listOtherFixes } from './Quality';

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
