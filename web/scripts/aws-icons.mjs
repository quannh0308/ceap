import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { homedir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const repo = resolve(here, '../..');
const out = resolve(process.argv[2] ?? join(repo, 'web/dist/aws-icons'));
const build = readFileSync(join(repo, 'docs/figures/build.py'), 'utf8');
const cache = process.env.AWS_ICONS_DIR ?? join(homedir(), '.cache/ceap-aws-icons');
const zip = join(cache, 'icons.zip');

function readConstant(name) {
  const m = build.match(new RegExp(`${name}\\s*=\\s*\\(?([\\s\\S]*?)\\)?\\n[A-Z]`));
  return [...(m?.[1] ?? '').matchAll(/"([^"]*)"/g)].map((x) => x[1]).join('');
}

function readIcons() {
  const prefixes = { SVC: readConstant('SVC'), RES: readConstant('RES'), GRP: readConstant('GRP') };
  prefixes.GEN = `${prefixes.RES}Res_General-Icons/Res_48_Light/Res_`;
  const block = build.slice(build.indexOf('ICONS = {'), build.indexOf('}', build.indexOf('ICONS = {')));
  const icons = {};
  for (const m of block.matchAll(/"([a-z0-9]+)":\s*(SVC|RES|GEN|GRP)\s*\+\s*"([^"]+)"/g)) icons[m[1]] = prefixes[m[2]] + m[3];
  return icons;
}

function readNeeded() {
  const source = readFileSync(join(repo, 'web/src/ui/AwsIcon.tsx'), 'utf8');
  const block = source.slice(source.indexOf('ICON_FILES'), source.indexOf('};', source.indexOf('ICON_FILES')));
  return [...new Set([...block.matchAll(/:\s*'([a-z0-9]+)'/g)].map((m) => m[1]))];
}

async function readPackage() {
  if (!existsSync(zip)) {
    const res = await fetch(readConstant('PACKAGE_URL'));
    if (!res.ok) throw new Error(`download the icon package: ${res.status}`);
    mkdirSync(cache, { recursive: true });
    writeFileSync(zip, Buffer.from(await res.arrayBuffer()));
  }
  const sum = createHash('sha256').update(readFileSync(zip)).digest('hex');
  if (sum !== readConstant('PACKAGE_SHA256')) throw new Error(`icon package checksum ${sum} does not match build.py`);
}

async function main() {
  try {
    await readPackage();
  } catch (err) {
    console.warn(`aws-icons: ${err.message}; the app shows plain glyphs instead`);
    return;
  }
  const icons = readIcons();
  mkdirSync(out, { recursive: true });
  for (const name of readNeeded()) {
    const member = icons[name];
    if (!member) throw new Error(`aws-icons: build.py has no icon ${name}`);
    writeFileSync(join(out, `${name}.svg`), execFileSync('unzip', ['-p', zip, member]));
  }
  console.log(`aws-icons: wrote ${readNeeded().length} icons to ${out}`);
}

await main();
