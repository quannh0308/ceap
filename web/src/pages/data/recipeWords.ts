import type { components } from '../../api/schema';
import { cents, count } from '../../lib/format';
import type { Tone } from '../../ui/Chip';
import { describeSeconds, flowAnchor, plainStepText } from '../work/flowWords';

export type RecipeDetail = components['schemas']['RecipeDetail'];
export type RecipeRun = components['schemas']['RecipeRun'];
export type RecipeMove = components['schemas']['RecipeMove'];
export type RecipeSummary = components['schemas']['RecipeSummary'];
export type RecipeSentence = components['schemas']['RecipeSentence'];
export type RecipeVersionInfo = components['schemas']['RecipeVersionInfo'];
export type RecipeBlockState = components['schemas']['RecipeBlockState'];
export type BlockName = components['parameters']['RecipeBlock'];
export type ChainName = 'train' | 'score' | 'experiment' | 'events';

interface RecipeBlockJson {
  source?: string;
  version?: number;
  settings?: Record<string, unknown>;
  app?: { app: string };
}

export interface RecipeJson {
  title?: string;
  purpose?: string;
  unit?: { kind?: string; key?: string[] };
  approve?: string;
  blocks?: Record<string, RecipeBlockJson>;
}

export const CHAINS: { chain: ChainName; flow: string; title: string; blocks: BlockName[] }[] = [
  { chain: 'train', flow: 'train', title: 'Learn', blocks: ['data', 'features', 'target', 'train', 'judge', 'accept'] },
  { chain: 'score', flow: 'score', title: 'Pick targets', blocks: ['score', 'store', 'monitor', 'filter', 'select', 'arm', 'send', 'measure'] },
  { chain: 'experiment', flow: 'experiment', title: 'Try a change', blocks: ['setup', 'trial', 'compare', 'promote'] },
  { chain: 'events', flow: 'events', title: 'Answer each event', blocks: ['score', 'filter', 'arm', 'send'] },
];

export const BLOCK_TITLES: Record<BlockName, string> = {
  data: 'Data', features: 'Features', target: 'Target', train: 'Train', judge: 'Judge', accept: 'Accept',
  score: 'Score', store: 'Store', monitor: 'Monitor', filter: 'Filter', select: 'Select', arm: 'Hold back', send: 'Send', measure: 'Measure',
  setup: 'Set up', trial: 'Trial', compare: 'Compare', promote: 'Promote',
};

export const BLOCK_ROLES: Record<BlockName, string> = {
  data: 'Reads the rows the model learns from.', features: 'Builds the inputs the model sees.', target: 'Says what the model learns to predict.',
  train: 'Trains a new model.', judge: 'Checks the new model against its bar.', accept: 'Makes the new model live once it passes.',
  score: 'Scores each unit with the live model.', store: 'Keeps the scores.', monitor: 'Watches the scores for drift.',
  filter: 'Drops the units that may not be asked.', select: 'Picks the targets.', arm: 'Holds some back so the result can be measured.',
  send: 'Sends the list to its destination.', measure: 'Measures what the list changed.',
  setup: 'Sets up a fair test of a change.', trial: 'Runs the change on the same data.', compare: 'Compares the change with the live recipe.',
  promote: 'Offers the change for Accept when it wins.',
};

/** unitPlural is the plural of a recipe's unit kind, "units" when it has none. */
export function unitPlural(kind?: string): string {
  return kind ? (UNIT_WORDS[kind] ?? `${kind.replace(/_/g, ' ')}s`) : 'units';
}

/** unitsOf is how a recipe's picks read on its pages: the noun the server gives them, such as the table's own row noun
 * for a recipe on a table's rows ("card payments"), else the plural of the recipe's unit kind. */
export function unitsOf(kind?: string, noun?: string): string {
  return noun && noun !== 'dataset' ? noun : unitPlural(kind);
}

/** blockRole says what a block is for, by the recipe's own units when it has them, so a recipe of customers reads
 * "Drops the customers that may not be asked". */
export function blockRole(block: BlockName, kind?: string, units = unitPlural(kind)): string {
  const role = BLOCK_ROLES[block];
  if (units === 'units') return role;
  return role.replace(/\bunits\b/g, units).replace(/\beach unit\b/g, `each of the ${units}`);
}

const SWAPPABLE: Record<string, BlockName[]> = {
  forecast: ['data', 'features', 'target', 'filter', 'select', 'send', 'measure'],
  classify: ['data', 'features', 'target', 'score', 'filter', 'select', 'send', 'measure'],
  rank: ['data', 'features', 'target', 'score', 'filter', 'select', 'send', 'measure'],
  segment: ['data', 'features', 'filter', 'select', 'send', 'measure'],
};

/** isSwappable says whether a person may put their own settings into a block of a recipe of this purpose. */
export function isSwappable(purpose: string | undefined, block: BlockName): boolean {
  return (SWAPPABLE[purpose ?? ''] ?? []).includes(block);
}

export const PURPOSE_WORDS: Record<string, string> = {
  forecast: 'Forecast', classify: 'Predict which', rank: 'Rank', segment: 'Groups', anomaly: 'Unusual days', changes: 'What changed',
};

/** PERSON_KINDS are the unit kinds whose units are people, as CEAP's own recipe rules count them. */
const PERSON_KINDS = ['customer', 'subscriber', 'card', 'account'];

/** purposeWords names what a recipe does; a classify recipe on people predicts who, and one on anything else, such as
 * the rows of a table, predicts which. */
export function purposeWords(purpose?: string, kind?: string): string {
  if (purpose === 'classify' && PERSON_KINDS.includes(kind ?? '')) return 'Predict who';
  return PURPOSE_WORDS[purpose ?? ''] ?? purpose ?? '';
}

/** isFinder says a recipe only finds things: with no target, score or select block it learns and picks no targets. */
export function isFinder(recipe: RecipeJson): boolean {
  const b = recipe.blocks ?? {};
  return !b.target && !b.score && !b.select;
}

/** chainsOf are the chains a recipe page draws: a finder draws only Learn. */
export function chainsOf(recipe: RecipeJson): typeof CHAINS {
  return isFinder(recipe) ? CHAINS.filter((c) => c.chain === 'train') : CHAINS;
}

const UNIT_WORDS: Record<string, string> = {
  zone_hour: 'zone-hours', 'zone-hour': 'zone-hours', customer: 'customers', subscriber: 'subscribers', card: 'cards', account: 'accounts', order: 'orders', row: 'rows', dataset: 'rows',
};

export function unitWords(kind?: string): string {
  return kind ? (UNIT_WORDS[kind] ?? kind.replace(/_/g, ' ')) : '';
}

const SOURCE_WORDS: Record<string, string> = { default: 'CEAP default', prompt: 'Your prompt', code: 'Your code' };

export function sourceWords(source?: string): string {
  return SOURCE_WORDS[source ?? 'default'] ?? 'CEAP default';
}

export type BlockStateName = 'ready' | 'running' | 'passed' | 'skipped' | 'failed' | 'stopped' | 'waiting for accept' | 'waiting for approval' | 'paused' | 'off';

export const STATE_TONES: Record<BlockStateName, Tone> = {
  ready: 'neutral', running: 'primary', passed: 'success', skipped: 'neutral', failed: 'error', stopped: 'warning', 'waiting for accept': 'warning', 'waiting for approval': 'warning', paused: 'warning', off: 'neutral',
};

/** chipOf is the chip a finished block shows, by the one rule CEAP's own page check reads: the block's own verdict,
 * and a block with no verdict, or one this page does not know, says only that it ran. */
export function chipOf(state: string, verdict?: string): { label: string; tone: Tone } {
  if (state !== 'passed' && state !== 'carried') return { label: state ? state[0].toUpperCase() + state.slice(1) : 'Ran', tone: STATE_TONES[state as BlockStateName] ?? 'neutral' };
  return CHIPS[verdict ?? ''] ?? { label: 'Ran', tone: 'success' };
}

const CHIPS: Record<string, { label: string; tone: Tone }> = {
  beat: { label: 'Beat the baseline', tone: 'success' },
  lost: { label: 'Lost to the baseline', tone: 'warning' },
  passed: { label: 'Passed', tone: 'success' },
  failed: { label: 'Did not pass', tone: 'warning' },
};

export interface BlockView {
  state: BlockStateName;
  run?: RecipeRun;
  block?: RecipeBlockState;
  reason?: string;
}

const PAUSED = /paused after \d+ failed runs/i;

/** runsOf lists the runs of one chain, newest first; a single-block run counts only for its own block. */
export function runsOf(runs: RecipeRun[], flow: string): RecipeRun[] {
  return runs.filter((r) => r.flow === flow).sort((a, b) => (b.startedAt ?? '').localeCompare(a.startedAt ?? ''));
}

function isPaused(run?: RecipeRun): run is RecipeRun {
  return run?.state === 'failed' && PAUSED.test(run.error ?? '');
}

function waitState(block: BlockName): BlockStateName {
  return block === 'send' ? 'waiting for approval' : 'waiting for accept';
}

const RECORD_STATES: Record<string, BlockStateName> = { passed: 'passed', carried: 'passed', failed: 'failed', skipped: 'skipped' };

function viewRecord(run: RecipeRun, rec: RecipeBlockState, block: BlockName): BlockView {
  const state = rec.state === 'waiting' ? waitState(block) : (RECORD_STATES[rec.state] ?? 'running');
  if (state !== 'failed') return { state, run, block: rec };
  return { state, run, block: { ...rec, sentence: undefined }, reason: errorWords(run.error ?? rec.sentence ?? 'This block failed.') };
}

function viewMissing(run: RecipeRun, block: BlockName, blocks: BlockName[]): BlockView {
  const firstMissing = blocks.find((b) => !run.blocks.some((x) => x.block === b));
  if (firstMissing !== block) return { state: 'ready' };
  if (run.state === 'running') return { state: 'running', run };
  const failedBlock = run.blocks.some((x) => x.state === 'failed');
  if (run.state === 'failed' && !failedBlock) return { state: 'failed', run, reason: errorWords(run.error ?? 'This run failed and recorded no reason.') };
  if (run.state === 'stopped') return { state: 'stopped', run, reason: errorWords(run.error ?? 'This run was stopped before it finished.') };
  return { state: 'ready' };
}

/** viewBlock is a block's state, its newest run and that run's record of it, from the run records. */
export function viewBlock(runs: RecipeRun[], flow: string, block: BlockName, blocks: BlockName[]): BlockView {
  const own = runsOf(runs, flow);
  if (isPaused(own[0])) return { state: 'paused', run: own[0], reason: errorWords(own[0].error ?? '') };
  const run = own.find((r) => r.mode !== 'single' || r.blocks.some((b) => b.block === block));
  if (!run) return { state: 'ready' };
  const rec = run.blocks.find((b) => b.block === block);
  if (run.state === 'waiting' && run.waitingBlock === block) return { state: waitState(block), run, block: rec };
  return rec ? viewRecord(run, rec, block) : viewMissing(run, block, blocks);
}

/** countWords says a block's counts: rows in, rows out and rows left out. */
export function countWords(b?: RecipeBlockState): string {
  if (!b) return '';
  const parts: string[] = [];
  if (b.in) parts.push(`${count(b.in)} in`);
  if (b.out || b.in) parts.push(`${count(b.out ?? 0)} out`);
  if (b.rejected) parts.push(`${count(b.rejected)} left out`);
  return parts.join(' · ');
}

/** timeWords says how long a block ran, from its output's start and end. */
export function timeWords(b?: RecipeBlockState): string {
  return b?.seconds ? `ran ${describeSeconds(b.seconds)}` : '';
}

/** blockFacts says a block run's cost, time and counts on one line. */
export function blockFacts(b?: RecipeBlockState): string {
  return [costWords(b), timeWords(b), countWords(b)].filter(Boolean).join(' · ');
}

export function costWords(b?: RecipeBlockState): string {
  if (b?.costUsd === undefined) return '';
  return b.costUsd > 0 ? `Cost ${cents(b.costUsd)}` : 'No cost';
}

const REJECT_WORDS: Record<string, string> = {
  opted_out: 'opted out', cool_down: 'in cool-down', cooldown: 'in cool-down', bad_score: 'had no usable score', ineligible: 'not eligible',
  quality: 'failed a quality check', trust: 'failed a trust check', trust_hold: 'held back by a trust check', duplicate: 'already on a list', rate_limit: 'over the send limit', no_contact: 'had no contact',
};

/** rejectWords says why a filter left units out, largest first, such as "12 opted out, 40 in cool-down". */
export function rejectWords(by?: Record<string, number>): string {
  if (!by) return '';
  return Object.entries(by).filter(([, n]) => n > 0).sort((a, b) => b[1] - a[1])
    .map(([k, n]) => `${count(n)} ${REJECT_WORDS[k] ?? reasonWords(k)}`).join(', ');
}

/** reasonWords says a reason key a filter wrote: a business rule by its name, any other key with spaces. */
function reasonWords(k: string): string {
  const words = k.replace(/_/g, ' ');
  return words.startsWith('rule:') ? `that break the rule "${words.slice(5)}"` : words;
}

const DAY_NAMES: Record<string, number> = { SUN: 0, MON: 1, TUE: 2, WED: 3, THU: 4, FRI: 5, SAT: 6 };
const WEEKDAY = new Intl.DateTimeFormat('en-GB', { weekday: 'long', timeZone: 'UTC' });
const SHORT_DAY = new Intl.DateTimeFormat('en-GB', { weekday: 'short', day: 'numeric', month: 'short', timeZone: 'UTC' });
const CLOCK = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23', timeZone: 'UTC' });

export function scheduleOf(recipe: RecipeJson, flow: string): string {
  const settings = recipe.blocks?.[flow === 'train' ? 'train' : 'score']?.settings;
  return flow === 'train' || flow === 'score' ? String(settings?.schedule ?? '') : '';
}

const SCHEDULE_FORMS: { re: RegExp; words: (m: RegExpExecArray) => string }[] = [
  { re: /^daily (\d{2}:\d{2})$/, words: (m) => `every day ${m[1]} UTC` },
  { re: /^weekly (SUN|MON|TUE|WED|THU|FRI|SAT) (\d{2}:\d{2})$/, words: (m) => `every ${WEEKDAY.format(new Date(Date.UTC(2026, 0, 4 + DAY_NAMES[m[1]])))} ${m[2]} UTC` },
  { re: /^monthly (\d{1,2}) (\d{2}:\d{2})$/, words: (m) => `every month on day ${m[1]}, ${m[2]} UTC` },
  { re: /^on_new_version$/, words: () => 'on each new version of the data' },
];

/** scheduleWords says a recipe schedule in words; a chain with no schedule runs only when started. */
export function scheduleWords(s: string): string {
  for (const f of SCHEDULE_FORMS) {
    const m = f.re.exec(s.trim());
    if (m) return f.words(m);
  }
  return 'by hand';
}

/** nextRun is the next time a schedule fires after now, or undefined when the chain runs only when started. */
export function nextRun(s: string, now: Date): Date | undefined {
  const p = s.trim().split(/\s+/);
  const clock = /^(\d{2}):(\d{2})$/.exec(p[p.length - 1] ?? '');
  if (!clock) return undefined;
  const fits = (d: Date): boolean => {
    if (p[0] === 'daily' && p.length === 2) return true;
    if (p[0] === 'weekly' && p.length === 3) return d.getUTCDay() === DAY_NAMES[p[1]];
    if (p[0] === 'monthly' && p.length === 3) return d.getUTCDate() === Number(p[1]);
    return false;
  };
  const next = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate(), Number(clock[1]), Number(clock[2])));
  for (let i = 0; i < 62; i++) {
    if (next.getTime() > now.getTime() && fits(next)) return next;
    next.setUTCDate(next.getUTCDate() + 1);
  }
  return undefined;
}

export function shortDay(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : SHORT_DAY.format(d);
}

export function whenWords(d: Date): string {
  return `${SHORT_DAY.format(d)} ${CLOCK.format(d)} UTC`;
}

const OPAQUE_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-|^[A-Za-z0-9_-]{20,}$/;
const UUID = /\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b/g;

/** personWords names who made a change: you, a teammate when CEAP holds only an id, or their address. */
export function personWords(by: string, me: string[]): string {
  if (by === 'you' || me.includes(by)) return 'you';
  if (by === 'migration') return 'CEAP, when it moved your models into recipes';
  return OPAQUE_ID.test(by) ? 'a teammate' : by;
}

/** peopleWords names each person id inside a server sentence, so "(accept by <id>)" reads "(accepted by you)". */
export function peopleWords(text: string, me: string[] = []): string {
  return text.replace(/\baccept by\b/g, 'accepted by').replace(UUID, (id) => personWords(id, me));
}

function byWords(by: string, me: string[]): string {
  if (by === 'auto' || by.startsWith('rule') || by.startsWith('auto')) return 'automatically';
  return `by ${personWords(by, me)}`;
}

export interface MoveLine {
  text: string;
  back?: { label: string; recipeVersion?: number; modelVersion?: number };
}

function backTo(m: RecipeMove, newest: boolean, label: string, model: boolean): MoveLine['back'] {
  if (!newest || !m.from) return undefined;
  if (m.from.recipeVersion === m.to.recipeVersion && m.from.modelVersion === m.to.modelVersion) return undefined;
  if (model) return { label: `${label} model ${m.from.modelVersion}`, modelVersion: m.from.modelVersion };
  return { label: `${label} version ${m.from.recipeVersion}`, recipeVersion: m.from.recipeVersion };
}

/** modelWords names a model version; version 0 is no trained model yet. */
export function modelWords(n: number): string {
  return n > 0 ? `model ${n}` : 'no trained model yet';
}

const MOVE_LINES: Record<RecipeMove['kind'], (m: RecipeMove, when: string, newest: boolean, by: string) => MoveLine> = {
  auto_promote: (m, when, newest) => ({ text: `Retrained ${when}, now model ${m.to.modelVersion}.`, back: backTo(m, newest, 'Roll back to', true) }),
  accept: (m, when, newest, by) => ({ text: `Accepted version ${m.to.recipeVersion}, ${when}, ${by}.`, back: backTo(m, newest, 'Roll back to', false) }),
  rollback: (m, when, _newest, by) => ({ text: `Rolled back to version ${m.to.recipeVersion}, ${modelWords(m.to.modelVersion)}, ${when}, ${by}.` }),
  retire: (m, when, newest, by) => ({ text: `Retired model ${m.from?.modelVersion ?? m.to.modelVersion}, ${when}, ${by}.`, back: backTo(m, newest, 'Bring back', true) }),
};

/** moveLine says one move of the live pointer, with the one-click way back where there is one. */
export function moveLine(m: RecipeMove, newest: boolean, me: string[] = []): MoveLine {
  return MOVE_LINES[m.kind](m, shortDay(m.at), newest, byWords(m.by, me));
}

/** errorWords drops the engine's error kind from a block failure, so it reads as plain words. */
export function errorWords(text: string): string {
  const plain = text.replace(/^(permanent|transient):\s*/i, '');
  return plain.charAt(0).toUpperCase() + plain.slice(1);
}

export interface BlockVersion {
  blockVersion: number;
  recipeVersion: number;
  source: string;
  rawSource: 'default' | 'prompt' | 'code';
  sentence: string;
  settings?: Record<string, unknown>;
  accepted: boolean;
  live: boolean;
}

function recipeOf(v: RecipeVersionInfo): RecipeJson | undefined {
  return v.recipe as RecipeJson | undefined;
}

function versionOf(v: RecipeVersionInfo, block: BlockName, accepted: Set<number>, live?: number): BlockVersion {
  const b: RecipeBlockJson = recipeOf(v)?.blocks?.[block] ?? {};
  const rawSource = (b.source ?? 'default') as BlockVersion['rawSource'];
  const { sentence = '' } = blockSettings(v, block);
  return { blockVersion: b.version ?? 1, recipeVersion: v.version, source: sourceWords(rawSource), rawSource, sentence, settings: b.settings, accepted: accepted.has(v.version), live: v.version === live };
}

function sameBlock(a: BlockVersion, b: BlockVersion): boolean {
  return a.blockVersion === b.blockVersion && JSON.stringify(a.settings) === JSON.stringify(b.settings);
}

/** blockVersions lists each version a block had, oldest first, with the first recipe version that carried it. */
export function blockVersions(detail: RecipeDetail, block: BlockName): BlockVersion[] {
  const accepted = new Set([...detail.moves.map((m) => m.to.recipeVersion), ...(detail.live ? [detail.live.recipeVersion] : [])]);
  const out: BlockVersion[] = [];
  for (const v of [...detail.versions].sort((a, b) => a.version - b.version)) {
    const next = versionOf(v, block, accepted, detail.live?.recipeVersion);
    const last = out[out.length - 1];
    if (last && sameBlock(last, next)) {
      last.accepted ||= next.accepted;
      last.live ||= next.live;
    }
    else out.push(next);
  }
  return out;
}

/** blockSettings is one block's settings and sentence in a recipe version. */
export function blockSettings(v: RecipeVersionInfo | undefined, block: BlockName): { settings?: Record<string, unknown>; sentence?: string } {
  return { settings: v ? recipeOf(v)?.blocks?.[block]?.settings : undefined, sentence: v?.words?.find((w) => w.block === block)?.sentence };
}

/** liveVersion is the recipe version the live pointer names. */
export function liveVersion(detail: RecipeDetail): RecipeVersionInfo | undefined {
  return detail.versions.find((v) => v.version === detail.live?.recipeVersion);
}

/** newestVersion is the highest recipe version, which a run of a recipe with no live version uses. */
export function newestVersion(detail: RecipeDetail): number | undefined {
  return detail.live ? undefined : Math.max(...detail.versions.map((v) => v.version));
}

/** proposedVersion is the newest recipe version when it is newer than the live one. */
export function proposedVersion(detail: RecipeDetail): RecipeVersionInfo | undefined {
  const newest = [...detail.versions].sort((a, b) => b.version - a.version)[0];
  const live = detail.live?.recipeVersion ?? 0;
  return newest && newest.version > live ? newest : undefined;
}

function listWords(items: string[]): string {
  if (items.length < 2) return items.join('');
  return `${items.slice(0, -1).join(', ')} and ${items[items.length - 1]}`;
}

const BAR = /^([a-z_]+)\s*(>=|<=|>|<)\s*([\d.]+)\s*(.*)$/;
const BAR_METRICS: Record<string, (n: number) => string> = {
  wape_gain: (n) => `the new forecast must miss by at least ${Math.round(n * 100)}% less than repeating the same hour a week earlier`,
  auc: (n) => `the new model must rank at least ${Math.round(n * 100)} of 100 pairs the right way round`,
  gain: (n) => `the new model must do at least ${Math.round(n * 100)}% better than the rule it replaces`,
};

/** barWords says a judge bar such as "wape_gain >= 0.10 every measure and band" in plain words. */
export function barWords(bar: string): string {
  const m = BAR.exec(bar.trim());
  if (!m) return bar;
  const [, metric, op, value, rest] = m;
  const said = BAR_METRICS[metric]?.(Number(value)) ?? `${settingName(metric)} must be ${op.startsWith('<') ? 'at most' : 'at least'} ${value}`;
  const where = /every measure and band/.test(rest) ? ', on every measure and every day band' : rest ? `, ${rest}` : '';
  return `${said}${where}`;
}

function lagWords(lags: Record<string, unknown>): string {
  return Object.entries(lags).map(([days, back]) => {
    const list = Array.isArray(back) ? listWords(back.map(String)) : settingWords(back);
    return `for days ${days.replace('-', ' to ')}, the same hour ${list} days earlier`;
  }).join('; ');
}

interface OrdersPlan {
  orders?: { dataset?: string; key?: string; ordered?: string; person?: string; version?: number };
}

function planWords(p: OrdersPlan): string {
  const o = p.orders;
  if (!o?.dataset) return 'none';
  const version = o.version ? `, version ${o.version}` : '';
  const words = (s: string | undefined, or: string) => (s ?? or).replace(/_/g, ' ');
  return `read from your ${words(o.dataset, 'data')} table${version}: one order per ${words(o.key, 'row')}, dated by ${words(o.ordered, 'its time')}, bought by ${words(o.person, 'a person')}`;
}

function objectWords(v: object, key: string): string {
  if (key === 'lags') return lagWords(v as Record<string, unknown>);
  if (key === 'plan') return planWords(v as OrdersPlan);
  if (key === 'rules' && 'rule' in v) {
    const r = v as { name?: string; rule?: string };
    return `keep only ${ruleWords(r.rule ?? '')} (the ${(r.name ?? 'rule').replace(/_/g, ' ')} rule)`;
  }
  const parts = Object.entries(v as Record<string, unknown>).map(([k, x]) => `${settingName(k)} ${settingWords(x, k)}`);
  return parts.length === 0 ? 'none' : parts.join('; ');
}

const VALUE_WORDS: Record<string, Record<string, string>> = {
  kind: { list_only: 'write the list and send nothing', route: 'send the list to a route', handoff: 'hand the list to your campaign tool', app: 'run your app', pairs: 'hold back a twin zone for each pick', salted: 'hold back a random share' },
  rule: { top_n: 'the highest scores', top_n_per_group: 'the highest scores in each group', bottom_n: 'the lowest scores', bottom_n_per_group: 'the lowest in each group', peak: 'the busiest and slowest hours', at_least: 'every score at or above the bar', at_most: 'every score at or below the bar', segment_in: 'whole groups', program: "the program's own rules" },
  pick: { latest_order: "each buyer's newest order" },
  label: { repurchase: 'orders again', column: 'a column condition', plan: 'an outcome of the plan' },
  measure: { invoice: 'orders, one per invoice' },
};

const STRING_SETTINGS: Record<string, (v: string) => string> = {
  schedule: (v) => (scheduleWords(v) === 'by hand' ? 'only when you start it' : scheduleWords(v)),
  bar: barWords,
};

function stringWords(v: string, key: string): string {
  return VALUE_WORDS[key]?.[v] ?? STRING_SETTINGS[key]?.(v) ?? (RULE_SHAPE.test(v) ? ruleWords(v) : v.replace(/_/g, ' '));
}

const RULE_SHAPE = /(?:>=|<=|!=|<>|=|>|<)|\bis (?:not )?null\b|\bin \(/i;
const RULE_NULL = /\b([a-z_][a-z0-9_]*) is (not )?null\b/gi;
const RULE_IN = /\b([a-z_][a-z0-9_]*) (not )?in \(([^)]*)\)/gi;
const RULE_CMP = /([A-Za-z_][A-Za-z0-9_]*)\s*(>=|<=|!=|<>|=|>|<)\s*('[^']*'|[^\s()]+)/g;
const CMP_WORDS: Record<string, string> = { '>=': 'is at least', '<=': 'is at most', '!=': 'is not', '<>': 'is not', '=': 'is', '>': 'is more than', '<': 'is less than' };

/** ruleWords says a rule expression over any table's columns from the expression's own shape, as the server's wording
 * layer does: "invoice is not null" reads "rows with an invoice", "churn = 'true'" reads "rows where churn is true". */
export function ruleWords(expr: string): string {
  const e = expr.trim();
  const only = /^([a-z_][a-z0-9_]*) is (not )?null$/i.exec(e);
  if (only) {
    const col = only[1].replace(/_/g, ' ');
    return only[2] ? `rows with ${/^[aeiou]/i.test(col) ? 'an' : 'a'} ${col}` : `rows with no ${col}`;
  }
  const said = e.replace(RULE_NULL, (_m, c: string, not?: string) => `${c} is ${not ? 'set' : 'blank'}`)
    .replace(RULE_IN, (_m, c: string, not: string | undefined, vals: string) => `${c} is ${not ? 'not ' : ''}${vals.split(',').map((v) => v.trim().replace(/^'|'$/g, '')).join(' or ')}`)
    .replace(RULE_CMP, (_m, c: string, op: string, v: string) => `${c} ${CMP_WORDS[op]} ${v.replace(/^'|'$/g, '')}`)
    .replace(/ \* /g, ' times ').replace(/ AND /g, ' and ').replace(/ OR /g, ' or ');
  return `rows where ${said.replace(/_/g, ' ')}`;
}

/** scalarWords says one setting value: a yes or no, a share, a known value in words, or a key with its underscores as
 * spaces, so no raw key reaches a page. */
function scalarWords(v: string | number | boolean, key: string): string {
  if (typeof v === 'boolean') return v ? 'yes' : 'no';
  if (typeof v === 'string') return stringWords(v, key);
  return key === 'zoneShare' ? `the zones with ${Math.round(v * 100)}% of the rides` : String(v);
}

function settingWords(v: unknown, key = ''): string {
  if (v === undefined || v === null) return 'not set';
  if (Array.isArray(v)) return v.length === 0 ? 'none' : listWords(v.map((x) => settingWords(x, key)));
  return typeof v === 'object' ? objectWords(v, key) : scalarWords(v as string | number | boolean, key);
}

/** settingLabel is a setting's name as a form label, such as "Top n" for top_n. */
export function settingLabel(k: string): string {
  const name = settingName(k);
  return name.charAt(0).toUpperCase() + name.slice(1);
}

const SETTING_NAMES: Record<string, string> = {
  kind: 'what it does', route: 'route', measure: 'it measures', measures: 'it forecasts', windowDays: 'days it measures for', schedule: 'when it runs',
  rule: 'it picks', n: 'how many', group: 'in each', pick: 'it scores', zoneShare: 'it reads', horizonDays: 'days ahead', leadMinutes: 'minutes ahead it sends',
  lags: 'past values', label: 'it learns who', bar: 'bar', plan: 'orders',
};

function settingName(k: string): string {
  return SETTING_NAMES[k] ?? k.replace(/([a-z])([A-Z])/g, '$1 $2').replace(/_/g, ' ').toLowerCase();
}

/** settingsDiff says, in words, each setting that differs between two versions of a block. */
export function settingsDiff(live?: Record<string, unknown>, proposed?: Record<string, unknown>): string[] {
  const keys = [...new Set([...Object.keys(live ?? {}), ...Object.keys(proposed ?? {})])].sort();
  return keys.filter((k) => JSON.stringify(live?.[k]) !== JSON.stringify(proposed?.[k]))
    .map((k) => `${settingName(k)}: ${settingWords(live?.[k], k)} becomes ${settingWords(proposed?.[k], k)}`);
}

/** settingsWords says a block's settings in words, one per line. */
export function settingsWords(settings?: Record<string, unknown>): string[] {
  return Object.entries(settings ?? {}).sort(([a], [b]) => a.localeCompare(b)).map(([k, v]) => `${settingName(k)}: ${settingWords(v, k)}`);
}

const TABLE_ID = /\b(?:ceap\.)?ds_[a-z0-9_]+\b/g;
const BARE_NUMBER = /(^|[^\d.,:-])(\d{4,})(?![\d:-])/g;

function tableWords(id: string): string {
  if (id.includes('find_forecast')) return 'the forecast table';
  if (id.includes('find_')) return "the finder's table";
  return 'your data table';
}

/** plainSentence formats a block's sentence for a reader: a table id reads as words, and a long bare count gets its
 * commas, while dates, times and years stay as written. */
export function plainSentence(text: string, me: string[] = []): string {
  return plainStepText(peopleWords(text, me)).replace(TABLE_ID, tableWords).replace(BARE_NUMBER, (all, lead: string, n: string) => {
    if (n.length === 4 && /^(19|20)\d\d$/.test(n)) return all;
    return lead + count(Number(n));
  });
}

/** pipelineLink is the recipe chain's flow on the Pipeline tab. */
export function pipelineLink(family: string, chain: ChainName, recipeId: string): string {
  return `/data/${family}/pipeline#${flowAnchor(`recipe-${chain}:${recipeId}`)}`;
}

