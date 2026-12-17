import { buildDemoCatalog, createAppState, findTemplateApp } from './apps';

test('the demo catalog reads every app manifest in the repo', () => {
  const ids = buildDemoCatalog().map((a) => a.id);
  expect(ids).toEqual(['anomaly-watch', 'catalog-fill', 'catalog-fill-grounded', 'csv-url-connector', 'customer-value', 'data-fix', 'data-insights', 'fraud-check', 'github-route', 'log-connector', 'rag-enrich', 'review-request', 'slack-ask']);
  const slack = buildDemoCatalog().find((a) => a.id === 'slack-ask');
  expect(slack?.runtime).toBe('lambda');
  expect(slack?.config).toContainEqual({ key: 'bot_token', secret: true });
});

test('the demo starts with two template apps and the default apps installed', () => {
  const state = createAppState();
  const chosen = Object.values(state.installs).filter((i) => i.installedBy !== 'ceap').map((i) => i.appId).sort();
  expect(chosen).toEqual(['catalog-fill', 'review-request']);
  expect(state.installs['data-insights']?.installedBy).toBe('ceap');
  expect(findTemplateApp(state, 'fraud-check')).toBe('fraud-check');
  expect(findTemplateApp(state, 'none')).toBeUndefined();
});
