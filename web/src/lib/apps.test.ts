import { describePermission, describePermissions, describeProvides, describeRuntime, listInstalledTemplates } from './apps';

const provides = { templates: ['t1'], channels: ['ask/slack'], methods: [], connectors: [], models: [], panels: [] };

test('permissions read in plain words', () => {
  expect(describePermission({ secrets: 'own' }, 'slack-ask', 'dev')).toBe('Reads its own secrets, stored under ceap/dev/app/slack-ask/.');
  expect(describePermission({ network: ['a.example', 'b.example'] }, 'x', 'dev')).toBe('Calls these internet hosts: a.example, b.example.');
  expect(describePermission({}, 'x', 'dev')).toBe('Needs no extra access.');
  expect(describePermissions([], 'x', 'dev')[0]).toMatch(/^Needs no extra access/);
});

test('provides lists only what the app has', () => {
  expect(describeProvides(provides)).toEqual(['Program templates: t1', 'Ask or send channels: ask/slack']);
  expect(describeRuntime('external')).toBe('Calls a service outside your account');
});

test('only installed apps offer templates', () => {
  const base = { version: '1', publisher: 'p', summary: 's', runtime: 'declarative' as const, provides };
  const installed = { appId: 'a', version: '1', registryVersion: 1, installedBy: 'x', installedAt: 'now' };
  expect(listInstalledTemplates([{ ...base, id: 'a', installed }, { ...base, id: 'b', provides: { ...provides, templates: ['t2'] } }])).toEqual(['t1']);
});
