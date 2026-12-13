import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { readmeStoryBlock, renderReadmeStory, sourceUrl, story } from './story';

const root = resolve(__dirname, '../../..');

test('every proof line and safety fact has a source that exists', () => {
  const sourced = [...story.proof, ...story.more, ...story.safe];
  expect(sourced.length).toBeGreaterThan(6);
  const missing = sourced.filter((s) => !s.source || !existsSync(resolve(root, s.source)));
  expect(missing).toEqual([]);
});

test('the README story block equals the rendered story', () => {
  const block = readmeStoryBlock(readFileSync(resolve(root, 'README.md'), 'utf8'));
  expect(block).toBe(renderReadmeStory(story));
});

test('the story has three steps, three proof lines and one coming-soon pack with no apps', () => {
  expect(story.steps.map((s) => s.title)).toEqual(['Understand your data', 'Act on what is wrong', 'Prove it worked']);
  expect(story.proof).toHaveLength(3);
  const soon = story.packs.filter((p) => p.comingSoon);
  expect(soon).toHaveLength(1);
  expect(soon[0].apps).toEqual([]);
});

test('every pack app is a real app folder', () => {
  const missing = story.packs.flatMap((p) => p.apps).filter((id) => !existsSync(resolve(root, 'apps', id, 'app.yaml')));
  expect(missing).toEqual([]);
});

test('readmeStoryBlock returns undefined without markers and sourceUrl points at the repo', () => {
  expect(readmeStoryBlock('# no story')).toBeUndefined();
  expect(sourceUrl('docs/x.md')).toBe('https://github.com/quannh0308/ceap/blob/main/docs/x.md');
});
