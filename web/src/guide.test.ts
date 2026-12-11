import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const docs = resolve(__dirname, '../../docs');
const guide = readFileSync(resolve(docs, '06-gui-guide.md'), 'utf8');

test.each([1, 2, 3, 4, 5, 6, 7, 8])('stage %i has a section and a screenshot file', (stage) => {
  expect(guide).toContain(`## Stage ${stage}:`);
  expect(guide).toContain(`](images/gui/stage-${stage}.png)`);
  expect(existsSync(resolve(docs, `images/gui/stage-${stage}.png`))).toBe(true);
});

test('the guide links the deploy steps', () => {
  expect(guide).toContain('## Deploy and use it for real');
  expect(guide).toContain('](07-install-on-aws.md)');
});

test('the guide shows the App Store screens', () => {
  expect(guide).toContain('## App Store');
  for (const name of ['app-store', 'app-install', 'program-apps']) {
    expect(guide).toContain(`](images/gui/${name}.png)`);
  }
});
