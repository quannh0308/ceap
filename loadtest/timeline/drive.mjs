#!/usr/bin/env node
// The timeline driver is a scripted customer, outside the product. It signs in as admin / admin, uploads one file the
// way the upload page does, then only reads GET /datasets/{id}/timeline until CEAP has understood the data on its own,
// waits for a person, or the time is up. It writes the timeline as JSON and markdown. It never starts, reruns,
// confirms or administers anything: routes.mjs refuses every other route before a request is sent.
import { mkdir, writeFile, stat } from 'node:fs/promises';
import { openAsBlob } from 'node:fs';
import { basename, extname, join } from 'node:path';
import { parseArgs } from 'node:util';
import { createRequire } from 'node:module';
import { execFileSync } from 'node:child_process';
import { checkRoute, isAllowed, isPageReadAllowed } from './routes.mjs';

const USAGE = `usage: node loadtest/timeline/drive.mjs --file <path> --id <name> [options]
  --api <url>          the API URL (default CEAP_API_URL, else the ApiUrl output of ceap-<stage>-control)
  --web <url>          the web app URL (default CEAP_WEB_URL, else the WebUrl output of ceap-<stage>-web)
  --stage <s>          the stage whose stack outputs give the URLs (default dev); uses the AWS CLI's own profile
  --mode <m>           browser, api or auto (default auto: browser up to --browser-max-mb, else api)
  --browser-max-mb <n> largest file the browser uploads in auto mode (default 100)
  --user <u>           dev sign-in user (default admin)
  --password <p>       dev sign-in password (default admin)
  --out <dir>          where the timeline JSON and markdown go (default loadtest/timeline/out)
  --poll-s <n>         seconds between timeline reads (default 30)
  --timeout-min <n>    stop reading after this many minutes (default 480)
  --wait-grace-min <n> stop once the timeline waits for a person this long (default 10)
  --self-test          check the route guard and exit`;

const SIGN_IN_EVERY_MS = 45 * 60_000;

export function readOptions(argv) {
  const { values } = parseArgs({
    args: argv, options: {
      api: { type: 'string', default: process.env.CEAP_API_URL }, web: { type: 'string', default: process.env.CEAP_WEB_URL }, stage: { type: 'string', default: 'dev' }, file: { type: 'string' }, id: { type: 'string' }, mode: { type: 'string', default: 'auto' },
      'browser-max-mb': { type: 'string', default: '100' }, user: { type: 'string', default: 'admin' }, password: { type: 'string', default: 'admin' },
      out: { type: 'string', default: join(import.meta.dirname, 'out') }, 'poll-s': { type: 'string', default: '30' },
      'timeout-min': { type: 'string', default: '480' }, 'wait-grace-min': { type: 'string', default: '10' }, 'self-test': { type: 'boolean', default: false },
    },
  });
  return values;
}

/** Client sends only allowed requests to the API, and signs in again before the token gets old or after a 401. */
class Client {
  constructor(api, user, password) {
    this.api = api.replace(/\/$/, '');
    this.user = user;
    this.password = password;
    this.token = '';
    this.signedAt = 0;
  }

  async signIn() {
    const res = await this.raw('POST', '/dev/login', { username: this.user, password: this.password, client: 'cli' }, false);
    if (!res.ok) throw new Error(`sign-in answered ${res.status}: ${await res.text()}`);
    const tokens = await res.json();
    this.token = tokens.idToken;
    this.signedAt = Date.now();
    return tokens;
  }

  async raw(method, path, body, auth = true) {
    checkRoute(method, path);
    const headers = { 'Content-Type': 'application/json' };
    if (auth) headers.Authorization = `Bearer ${this.token}`;
    return fetch(`${this.api}${path}`, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  }

  async call(method, path, body) {
    if (!this.token || Date.now() - this.signedAt > SIGN_IN_EVERY_MS) await this.signIn();
    let res = await this.raw(method, path, body);
    if (res.status === 401) {
      await this.signIn();
      res = await this.raw(method, path, body);
    }
    if (!res.ok) throw new Error(`${method} ${path} answered ${res.status}: ${await res.text()}`);
    return res.json();
  }
}

function formatOf(file) {
  const ext = extname(file).toLowerCase();
  if (ext === '.csv') return 'csv';
  if (ext === '.parquet') return 'parquet';
  throw new Error('the file must be .csv or .parquet');
}

async function postForm(upload, blob, name) {
  const form = new FormData();
  for (const [k, v] of Object.entries(upload.fields)) form.append(k, v);
  form.append('file', blob, name);
  const res = await fetch(upload.url, { method: 'POST', body: form });
  if (!res.ok) throw new Error(`the upload form answered ${res.status}`);
}

async function putParts(client, id, version, up, blob) {
  const parts = [];
  for (let first = 1; first <= up.partCount; first += 100) {
    const numbers = Array.from({ length: Math.min(100, up.partCount - first + 1) }, (_, i) => first + i);
    const signed = await client.call('POST', `/datasets/${id}/upload/parts`, { version, partNumbers: numbers });
    for (const u of signed.urls) {
      const start = (u.part - 1) * up.partSize;
      const body = blob.slice(start, Math.min(start + up.partSize, up.size));
      const res = await fetch(u.url, { method: 'PUT', body });
      const etag = res.headers.get('ETag');
      if (!res.ok || !etag) throw new Error(`part ${u.part} answered ${res.status}`);
      parts.push({ part: u.part, etag });
    }
  }
  await client.call('POST', `/datasets/${id}/upload/complete`, { version, parts });
}

/** uploadByApi registers the next version and uploads it by the same routes the upload page uses. */
export async function uploadByApi(client, id, file) {
  const size = (await stat(file)).size;
  const blob = await openAsBlob(file);
  const reg = await client.call('POST', '/datasets', { id, format: formatOf(file), fileName: basename(file), size });
  if (reg.multipart) await putParts(client, id, reg.version, reg.multipart, blob);
  else await postForm(reg.upload, blob, basename(file));
  return reg.version;
}

function loadPlaywright() {
  const require = createRequire(join(import.meta.dirname, '..', '..', 'web', 'package.json'));
  return require('playwright-core');
}

/** uploadByBrowser signs in on the web page with the dev pair, uploads the file on the upload page and closes. */
export async function uploadByBrowser(opts, client) {
  const { chromium } = loadPlaywright();
  const browser = await chromium.launch({ executablePath: process.env.CEAP_CHROMIUM_PATH || undefined });
  const apiOrigin = new URL(opts.api).origin;
  let version = 0;
  try {
    const page = await browser.newPage();
    await page.route('**/*', (route) => {
      const url = new URL(route.request().url());
      if (url.origin !== apiOrigin) return route.continue();
      const path = url.pathname.replace(new URL(opts.api).pathname.replace(/\/$/, ''), '') || '/';
      return isPageReadAllowed(route.request().method(), path) ? route.continue() : route.abort('blockedbyclient');
    });
    page.on('response', async (res) => {
      if (res.request().method() === 'POST' && /\/datasets$/.test(new URL(res.url()).pathname) && res.ok()) version = (await res.json()).version;
    });
    await page.goto(opts.web);
    await page.locator('form[aria-label="Dev sign-in"] input[name="username"]').fill(opts.user);
    await page.locator('form[aria-label="Dev sign-in"] input[name="password"]').fill(opts.password);
    await page.getByRole('button', { name: 'Sign in with password' }).click();
    await page.getByRole('button', { name: 'Sign out' }).first().waitFor({ timeout: 60_000 });
    await page.goto(new URL('/data/new', opts.web).toString());
    const form = page.getByRole('form', { name: 'Upload a file' });
    await form.locator('input[type="file"]').setInputFiles(opts.file);
    await form.getByLabel('Name in CEAP').fill(opts.id);
    await form.getByRole('button', { name: 'Upload' }).click();
    await page.getByText(/^Uploaded\./).first().waitFor({ timeout: 30 * 60_000 });
  } finally {
    await browser.close();
  }
  if (!version) version = (await client.call('GET', `/datasets/${opts.id}`)).version;
  return version;
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

/** watch reads the timeline until CEAP understood the data, waited for a person past the grace, or the time is up. */
export async function watch(client, id, version, opts, now = () => Date.now(), pause = sleep) {
  const started = now();
  const changes = [];
  let last;
  let waitingSince = 0;
  for (;;) {
    const t = await client.call('GET', `/datasets/${id}/timeline?version=${version}`);
    const done = t.steps.filter((s) => s.state === 'done').length;
    if (!last || last.state !== t.state || last.done !== done) changes.push({ at: new Date(now()).toISOString(), state: t.state, stepsDone: done, words: t.words });
    last = { ...t, done };
    if (t.state === 'understood') return { timeline: t, changes, stopped: 'understood' };
    if (t.state === 'failed') return { timeline: t, changes, stopped: 'failed' };
    waitingSince = t.state === 'waiting' ? waitingSince || now() : 0;
    if (waitingSince && now() - waitingSince >= opts.waitGraceMs) return { timeline: t, changes, stopped: 'waiting for a person' };
    if (now() - started >= opts.timeoutMs) return { timeline: t, changes, stopped: 'time is up' };
    await pause(opts.pollMs);
  }
}

function clock(seconds) {
  const s = Math.max(0, Math.round(seconds));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  return `${h}:${String(m).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`;
}

/** toMarkdown is the human report of one run: the outcome line, then each step's start after the upload and its time. */
export function toMarkdown(result, meta) {
  const t = result.timeline;
  const up = Date.parse(t.uploadedAt ?? meta.uploadedAt);
  const rows = t.steps.map((s) => {
    const from = s.startedAt ? clock((Date.parse(s.startedAt) - up) / 1000) : '';
    return `| ${s.name} | ${s.trigger} | ${from} | ${s.state === 'done' ? clock(s.seconds) : ''} | ${s.state} |`;
  });
  return [
    `# ${t.id} version ${t.version}`, '',
    `- ${t.words}`, `- Stopped because: ${result.stopped}`, `- Uploaded by: ${meta.mode}, file ${meta.file} (${meta.bytes} bytes)`,
    `- Uploaded at: ${t.uploadedAt ?? meta.uploadedAt}`, `- Understood at: ${t.understoodAt ?? 'not yet'}`, '',
    '| Step | Started by | Starts after upload | Took | State |', '| --- | --- | --- | --- | --- |', ...rows, '',
  ].join('\n');
}

function selfTest() {
  const must = [['POST', '/dev/login'], ['POST', '/datasets'], ['GET', '/datasets/taxi/timeline?version=2'], ['POST', '/datasets/taxi/upload/complete']];
  const never = [['PATCH', '/datasets/taxi/schema'], ['POST', '/datasets/taxi/cube'], ['POST', '/datasets/taxi/brain/learn'], ['POST', '/families/taxi/models/forecast/runs'],
    ['POST', '/runs/r1/approve'], ['POST', '/datasets/taxi/insights/run'], ['PUT', '/org/enforce'], ['POST', '/families/remine'], ['GET', '/families/taxi/questions'],
    ['DELETE', '/datasets/taxi/upload'], ['POST', '/datasets/taxi/actions/a1/start'], ['POST', '/apps/x/install']];
  const bad = [...must.filter(([m, p]) => !isAllowed(m, p)), ...never.filter(([m, p]) => isAllowed(m, p) || isPageReadAllowed(m, p))];
  if (bad.length) throw new Error(`route guard wrong for ${JSON.stringify(bad)}`);
  console.log(`route guard ok: ${must.length} allowed, ${never.length} refused`);
}

async function selfTestWatch() {
  const step = (state) => ({ step: 'cube', name: 'Build the summary table', trigger: 'upload', state, seconds: 60, startedAt: '2026-12-20T10:01:00Z' });
  const reads = [{ state: 'working', steps: [step('running')] }, { state: 'working', steps: [step('done')] }, { state: 'understood', steps: [step('done')] }];
  const sent = [];
  const fake = { call: async (m, p) => { sent.push(`${m} ${p}`); return { id: 'x', version: 1, words: 'w', uploadedAt: '2026-12-20T10:00:00Z', ...reads.shift() }; } };
  let t = 0;
  const r = await watch(fake, 'x', 1, { pollMs: 1, timeoutMs: 1e9, waitGraceMs: 1e9 }, () => t, async () => { t += 30_000; });
  if (r.stopped !== 'understood' || r.changes.length !== 3 || sent.some((x) => x !== 'GET /datasets/x/timeline?version=1')) throw new Error(`watch ${JSON.stringify(r)}`);
  if (!toMarkdown(r, { mode: 'api', file: 'x.csv', bytes: 1 }).includes('| Build the summary table | upload | 0:01:00 | 0:01:00 | done |')) throw new Error('markdown');
  const waiting = { call: async () => ({ id: 'x', version: 1, words: 'w', state: 'waiting', steps: [] }) };
  t = 0;
  const w = await watch(waiting, 'x', 1, { pollMs: 1, timeoutMs: 1e9, waitGraceMs: 600_000 }, () => t, async () => { t += 60_000; });
  if (w.stopped !== 'waiting for a person') throw new Error(`waiting ${w.stopped}`);
  console.log('watch ok: stops when understood or after the waiting grace, and only reads the timeline');
}

/** stackOutput reads one output of a stage's stack with the AWS CLI; it is read only. */
function stackOutput(stack, key) {
  const out = execFileSync('aws', ['cloudformation', 'describe-stacks', '--stack-name', stack, '--query', `Stacks[0].Outputs[?OutputKey=='${key}'].OutputValue`, '--output', 'text'], { encoding: 'utf8' });
  return out.trim();
}

async function main() {
  const o = readOptions(process.argv.slice(2));
  if (o['self-test']) {
    selfTest();
    return selfTestWatch();
  }
  if (!o.file || !o.id) throw new Error(USAGE);
  if (!/^[a-z][a-z0-9]{1,7}$/.test(o.stage)) throw new Error('--stage must be 2-8 lower case letters or digits');
  o.api ||= stackOutput(`ceap-${o.stage}-control`, 'ApiUrl');
  if (o.mode !== 'api') o.web ||= stackOutput(`ceap-${o.stage}-web`, 'WebUrl');
  const bytes = (await stat(o.file)).size;
  const mode = o.mode === 'auto' ? (bytes <= Number(o['browser-max-mb']) * 1024 * 1024 && o.web ? 'browser' : 'api') : o.mode;
  if (mode === 'browser' && !o.web) throw new Error('--mode browser needs --web');
  const client = new Client(o.api, o.user, o.password);
  await client.signIn();
  const uploadedAt = new Date().toISOString();
  const version = mode === 'browser' ? await uploadByBrowser(o, client) : await uploadByApi(client, o.id, o.file);
  console.log(`uploaded ${o.id} version ${version} by ${mode}; reading its timeline`);
  const result = await watch(client, o.id, version, { pollMs: Number(o['poll-s']) * 1000, timeoutMs: Number(o['timeout-min']) * 60_000, waitGraceMs: Number(o['wait-grace-min']) * 60_000 });
  const meta = { mode, file: basename(o.file), bytes, uploadedAt };
  await mkdir(o.out, { recursive: true });
  const stem = join(o.out, `${o.id}-v${version}`);
  await writeFile(`${stem}.json`, `${JSON.stringify({ ...meta, ...result }, null, 2)}\n`);
  await writeFile(`${stem}.md`, toMarkdown(result, meta));
  console.log(`${result.timeline.words} (${result.stopped}); wrote ${stem}.json and ${stem}.md`);
}

if (import.meta.url === `file://${process.argv[1]}`) {
  main().catch((e) => {
    console.error(e.message);
    process.exit(1);
  });
}
