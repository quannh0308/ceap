import { describePermission, describePermissions, describeProvides, describeRuntime, findTemplateUsers, listCategories, listInstalledTemplates } from './apps';

const provides = { templates: ['t1'], channels: ['ask/slack'], methods: [], connectors: [], models: [], panels: [] };

test('permissions read in plain words', () => {
  expect(describePermission({ secrets: 'own' }, 'slack-ask', 'dev')).toMatch(/^Keeps its own secrets.*\(ceap\/dev\/app\/slack-ask\/\)\.$/);
  expect(describePermission({ network: ['a.example', 'b.example'] }, 'x', 'dev')).toBe('Talks to these internet sites: a.example, b.example.');
  expect(describePermission({}, 'x', 'dev')).toBe('Needs no extra access.');
  expect(describePermission({ bedrock: ['m1', 'm2'] }, 'x', 'dev')).toBe('Calls only these AI models in your account: m1, m2.');
  expect(describePermission({ vectors: 'own' }, 'x', 'dev')).toBe('Keeps its own search index of your reference text in your account.');
  expect(describePermissions([], 'x', 'dev')[0]).toMatch(/^Needs no extra access/);
});

test('provides and categories list only what the app has', () => {
  expect(describeProvides(provides)).toEqual(['Ready-made programs: T1', 'Ways to ask people: Slack']);
  expect(listCategories(provides)).toEqual(['Templates', 'Ask people']);
  expect(describeRuntime('external')).toBe('Calls a service outside your cloud account');
});

test('only installed apps offer templates, and template users are found', () => {
  const base = { version: '1', publisher: 'p', summary: 's', runtime: 'declarative' as const, provides };
  const installed = { appId: 'a', version: '1', registryVersion: 1, installedBy: 'x', installedAt: 'now' };
  expect(listInstalledTemplates([{ ...base, id: 'a', installed }, { ...base, id: 'b', provides: { ...provides, templates: ['t2'] } }])).toEqual(['t1']);
  expect(findTemplateUsers(['catalog-fill'], ['catalog-fill', 'catalog-fill-full', 'catalogue', 'review-request'])).toEqual(['catalog-fill', 'catalog-fill-full']);
});

test('a stage app reads its stages and its Glue runtime', () => {
  const provides = { templates: [], channels: [], methods: [], connectors: [], models: [], panels: [], stages: ['features/column,event', 'model/column/scores'] };
  expect(describeProvides(provides)).toEqual(['Model stages it can replace: features of column or event outcomes, model of column outcomes, writes scores']);
  expect(listCategories(provides)).toEqual(['Model stages']);
  expect(describeRuntime('glue')).toMatch(/no internet/);
});
