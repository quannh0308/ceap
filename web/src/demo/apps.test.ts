import { buildDemoCatalog, createAppState, findTemplateApp } from './apps';

test('the demo catalog reads every app manifest in the repo', () => {
  const ids = buildDemoCatalog().map((a) => a.id);
  expect(ids).toEqual(['catalog-fill', 'csv-url-connector', 'data-fix', 'data-insights', 'fraud-check', 'github-route', 'review-request', 'slack-ask']);
  const slack = buildDemoCatalog().find((a) => a.id === 'slack-ask');
  expect(slack?.runtime).toBe('lambda');
  expect(slack?.config).toContainEqual({ key: 'bot_token', secret: true });
});

test('the demo starts with two template apps installed', () => {
  const state = createAppState();
  expect(Object.keys(state.installs).sort()).toEqual(['catalog-fill', 'review-request']);
  expect(findTemplateApp(state, 'fraud-check')).toBe('fraud-check');
  expect(findTemplateApp(state, 'none')).toBeUndefined();
});
