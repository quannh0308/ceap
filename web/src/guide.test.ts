import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const docs = resolve(__dirname, '../../docs');
const guide = readFileSync(resolve(docs, '06-gui-guide.md'), 'utf8');

test.each(['Home', 'Data', 'Programs', 'A run', 'New program', 'Apps', 'Settings'])('the guide has a %s section', (name) => {
  expect(guide).toContain(`## ${name}\n`);
});

test('every screenshot the guide shows exists', () => {
  const images = [...guide.matchAll(/\]\((images\/gui\/[a-z-]+\.png)\)/g)].map((m) => m[1]);
  expect(images.length).toBeGreaterThanOrEqual(17);
  for (const image of images) expect(existsSync(resolve(docs, image))).toBe(true);
});

test('the guide no longer describes the old navigation', () => {
  expect(guide).not.toMatch(/## Stage \d|Agent tokens|App Store/);
});

test('the guide links the deploy steps', () => {
  expect(guide).toContain('## Deploy and use it for real');
  expect(guide).toContain('](07-install-on-aws.md)');
});
