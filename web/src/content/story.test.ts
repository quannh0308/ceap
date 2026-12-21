import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { comingTasks, readmeStoryBlock, renderReadmeStory, sourceUrl, story, type Tile } from './story';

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

test('the story has three steps, three proof lines and no coming-soon pack', () => {
  expect(story.steps.map((s) => s.title)).toEqual(['Understand your data', 'Pick targets', 'Measure the result']);
  expect(story.proof).toHaveLength(3);
  expect(story.packs.filter((p) => p.comingSoon)).toEqual([]);
});

test('every coming label names an open task of the spec it links to', () => {
  const tasks = readFileSync(resolve(root, comingTasks), 'utf8');
  const labels = [...story.steps, ...story.example.parts, story.pipelines, ...story.pipelines.items].flatMap((x) => (x.coming ? [x.coming] : []));
  expect(labels.length).toBeGreaterThan(8);
  expect(labels.filter((t) => !tasks.includes(`- [ ] ${t}. `))).toEqual([]);
});

test('the pipelines figure draws every block of the story, with its coming task', () => {
  for (const file of ['docs/figures/pipelines.svg', 'docs/figures/pipelines-narrow.svg']) {
    const words = [...readFileSync(resolve(root, file), 'utf8').matchAll(/<text[^>]*>([^<]*)<\/text>/g)].map((m) => m[1]).join(' ');
    const missing = story.pipelines.items.flatMap((p) => [p.title.toUpperCase(), ...(p.blocks ?? [])]).filter((b) => !words.includes(b));
    expect(missing).toEqual([]);
    expect(words).not.toContain('<script');
  }
});

function numbersIn(text: string): string[] {
  return (text.match(/\d[\d,]*(?:\.\d+)?/g) ?? []).map((n) => n.replace(/\.$/, ''));
}

test('every welcome number appears in the source it links to', () => {
  const w = story.welcome;
  const claims = [
    { text: [w.hero.dataset, ...w.hero.steps.map((s) => s.line)].join(' '), sources: [w.hero.source] },
    ...w.tiles.map((t) => ({ text: `${t.title} ${t.line}`, sources: t.sources })),
  ];
  const missing = claims.flatMap((c) => {
    const body = c.sources.map((s) => readFileSync(resolve(root, s), 'utf8')).join('\n');
    return numbersIn(c.text).filter((n) => !body.includes(n)).map((n) => `${n} not in ${c.sources.join(', ')}`);
  });
  expect(missing).toEqual([]);
});

test('the hero walks both loops, and its figures show only numbers from its source', () => {
  const { hero } = story.welcome;
  expect(hero.steps.map((s) => `${s.loop}:${s.label}`)).toEqual([
    '0:Explore', '0:Insights', '0:Fix the data', '0:Run a pipeline', '1:Watch', '1:Find the gap', '1:Adapt', '1:Rebuild',
  ]);
  const body = readFileSync(resolve(root, hero.source), 'utf8');
  const figText = hero.steps.flatMap((s) => [s.fig.big, s.fig.small, s.fig.note ?? '', ...(s.fig.runs ?? []).flatMap((r) => [r.what, r.when]), ...(s.fig.bars ?? []).map((b) => b.text), ...(s.fig.range ?? []).map(String), s.fig.limit === undefined ? '' : String(s.fig.limit)]);
  expect(numbersIn(figText.join(' ')).filter((n) => !body.includes(n))).toEqual([]);
  const unmatched = hero.steps.flatMap((s) => (s.fig.bars ?? []).filter((b) => Number.parseFloat(b.text) !== b.value).map((b) => b.label));
  expect(unmatched).toEqual([]);
  expect(hero.feed.short.split(/\s+/).length).toBeLessThanOrEqual(3);
  expect(hero.steps.every((s) => s.label.split(/\s+/).length <= 3)).toBe(true);
  expect(story.welcome.tiles.map((t) => t.id)).toEqual(['asks', 'enrich', 'scale']);
});

test('the tile figures draw the numbers their words state', () => {
  const [asks, enrich, scale] = story.welcome.tiles as Required<Tile>[];
  const read = (t: Tile) => t.sources.map((s) => readFileSync(resolve(root, s), 'utf8')).join('\n');
  const share = (p: [number, number]) => `${((p[0] / p[1]) * 100).toFixed(1)}%`;
  expect(read(asks)).toContain(`${asks.treated[0]} of ${asks.treated[1]} answered (${share(asks.treated)})`);
  expect(read(asks)).toContain(`${asks.control[0]} of ${asks.control[1]} (${share(asks.control)})`);
  expect(read(enrich)).toContain(`${enrich.right[0]} of ${enrich.right[1]}, ${share(enrich.right)}`);
  expect(read(enrich)).toContain(`${enrich.baseline.toFixed(1)}%`);
  expect(read(scale)).toContain(`about $${scale.cost}`);
  expect(read(scale)).toContain(`READY in ${scale.minutes[0]} min`);
  expect(read(scale)).toContain(`live run ${scale.minutes[1]} min`);
});

test('every pack and safety fact has a short label and an icon', () => {
  const unlabelled = [...story.packs, ...story.safe].filter((x) => !x.short || !x.icon);
  expect(unlabelled).toEqual([]);
});

test('every pack app is a real app folder', () => {
  const missing = story.packs.flatMap((p) => p.apps).filter((id) => !existsSync(resolve(root, 'apps', id, 'app.yaml')));
  expect(missing).toEqual([]);
});

test('readmeStoryBlock returns undefined without markers and sourceUrl points at the repo', () => {
  expect(readmeStoryBlock('# no story')).toBeUndefined();
  expect(sourceUrl('docs/x.md')).toBe('https://github.com/quannh0308/ceap/blob/main/docs/x.md');
});
