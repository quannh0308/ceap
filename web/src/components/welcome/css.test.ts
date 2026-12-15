import { readdirSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const src = resolve(__dirname, '../..');

function cssFiles(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const path = resolve(dir, e.name);
    if (e.isDirectory()) return cssFiles(path);
    return e.name.endsWith('.css') ? [path] : [];
  });
}

test('every stylesheet closes each block it opens, so a later file is not swallowed by an open media query', () => {
  const open = cssFiles(src).filter((f) => {
    const text = readFileSync(f, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '').replace(/'[^']*'|"[^"]*"/g, '');
    return (text.match(/{/g) ?? []).length !== (text.match(/}/g) ?? []).length;
  });
  expect(open).toEqual([]);
});
