import { plainWords } from '../../lib/plainWords';
import type { components } from '../../api/schema';

export type WrittenBrief = components['schemas']['WrittenBrief'];
export type BriefSuggestion = components['schemas']['BriefSuggestion'];
export type BriefItem = components['schemas']['BriefItem'];
export type PracticeState = components['schemas']['PracticeState'];
export type BriefDomain = components['schemas']['BriefDomain'];

/** DATA_STATES name a practice's data state: `chip` on the brief's chip, `label` in full in its tooltip. */
export const DATA_STATES: Record<PracticeState['data'], { chip: string; label: string; tone: 'success' | 'warning' | 'neutral' | 'error' }> = {
  in_force: { chip: 'In force', label: 'Already in force', tone: 'neutral' },
  agrees: { chip: 'Data agrees', label: 'Your data agrees', tone: 'success' },
  against: { chip: 'Data disagrees', label: 'Your data speaks against it', tone: 'warning' },
  not_checked: { chip: 'Not checked', label: 'Not checked on your data', tone: 'neutral' },
};

/** SETTERS name who sets a practice's lever: `chip` on the brief's chip, `label` in full in its tooltip. */
export const SETTERS: Record<PracticeState['setter'], { chip: string; label: string }> = {
  you: { chip: 'Your call', label: 'Yours to set' },
  not_you: { chip: 'Not your call', label: 'Not yours to set' },
};

export const DOMAINS: { id: string; label: string }[] = [
  { id: 'city_taxi', label: 'City taxi trips' },
  { id: 'card_payments', label: 'Card payments' },
  { id: 'mobile_money', label: 'Mobile money' },
  { id: 'telecom_subscribers', label: 'Telecom subscribers' },
  { id: 'system_logs', label: 'System logs' },
  { id: 'online_shop', label: 'Online shop' },
  { id: 'other', label: 'Other data' },
];

const CONTROLS = ['See the plan', 'See the data', 'Pick a kind', 'Change', 'More', 'Source', ...[...Object.values(DATA_STATES), ...Object.values(SETTERS)].flatMap((s) => [s.label, s.chip])];
const TRAILING_CONTROL = new RegExp(`\\s*(?:·\\s*)?(?:${CONTROLS.join('|')})\\.?\\s*$`);

/** dropControls takes the control and chip words off the end of a stored text, because the brief draws them as buttons and chips. */
export function dropControls(text: string): string {
  let rest = text.trim();
  for (let next = rest.replace(TRAILING_CONTROL, ''); next !== rest; next = rest.replace(TRAILING_CONTROL, '')) rest = next;
  return plainWords(rest.replace(/\s*·\s*$/, ''));
}

/** splitTitle cuts the run-in title off the front of a section text, so it can be drawn bold; with no match the title leads the text. */
export function splitTitle(text: string, title: string): { title: string; rest: string } {
  return text.startsWith(title) ? { title, rest: text.slice(title.length) } : { title, rest: ` ${text}` };
}

/** describePhone is the one key value a section shows at 390 px, read from its sentence; with no match it is the whole sentence. */
export function describePhone(section: 'built' | 'runs' | 'cost', text: string): string {
  const built = /(\d[\d,]*) tables in S3 Tables \(([^)]+)\)/.exec(text);
  if (section === 'built' && built) return `Built ${built[1]} tables, ${built[2]}.`;
  const next = /Next: ([^.]+)\./.exec(text);
  if (section === 'runs' && next) return `Runs on its own: next ${next[1]}.`;
  const cost = /(about|under) (\d[\d.,]* USD) a quiet day/.exec(text);
  if (section === 'cost' && cost) return `Costs ${cost[1]} ${cost[2]} a quiet day.`;
  return dropControls(text);
}

const NUMBER = /\d[\d,.:]*%?/g;

function numbersOf(text: string): string[] {
  return (text.match(NUMBER) ?? []).map((n) => n.replace(/[.,:]+$/, ''));
}

/** shownIn says whether the brief already says a text: it has two or more numbers and one brief item holds all of them. */
export function shownIn(text: string, briefTexts: string[]): boolean {
  const nums = numbersOf(text);
  if (nums.length < 2) return false;
  return briefTexts.some((b) => {
    const held = new Set(numbersOf(b));
    return nums.every((n) => held.has(n));
  });
}

/** briefTexts is every Learnt and Suggests text of the brief, the texts the evidence under it must not repeat. */
export function briefTexts(brief?: WrittenBrief): string[] {
  return brief ? [...brief.learnt.map((l) => l.text), ...brief.suggests.map((s) => s.text)] : [];
}

/** describeStale is the label of the stored sections when they were written for an older family state. */
export function describeStale(brief: WrittenBrief, current?: number): string | undefined {
  if (!brief.stale && !brief.reading) return undefined;
  const now = current !== undefined && current !== brief.main.version ? `version ${current}` : 'the newest version';
  return `Analysed, Learnt and Suggests: written for version ${brief.main.version}; ${now} is being read. Built, Runs and Cost: now.`;
}

/** describeVersion is the muted last line: the version the stored sections were written for and when. */
export function describeVersion(brief: WrittenBrief, name: string): string {
  if (brief.version) return plainWords(brief.version);
  const at = new Date(brief.writtenAt);
  const day = at.toLocaleDateString('en-GB', { day: 'numeric', month: 'short', timeZone: 'UTC' });
  const time = at.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit', timeZone: 'UTC' });
  return `Written for ${name} version ${brief.main.version}, ${day} ${time} UTC. Built, Runs and Cost: now.`;
}

const MEASURED = /^Measured on your data, the (.+?) forecast is (off by .+)\.$/;
const BAND = /off by ([\d.]+)%(?: a ([\w-]+))? for days (\d+ to \d+), a gain of ([\d.]+)%(?: over the same hour a week earlier)?/g;

function baseline(error: number, gain: number): string {
  return gain >= 100 ? 'more' : `${((error / (1 - gain / 100))).toFixed(1)}%`;
}

/** plainMeasured says a measured forecast as two errors side by side, the forecast's and the same hour a week
 * earlier's, as the Pipeline judge line does, since "a gain of 23%" reads as more rides. */
export function plainMeasured(text: string): string {
  const m = MEASURED.exec(text);
  if (!m) return text;
  const bands = [...m[2].matchAll(BAND)];
  if (bands.length === 0) return text;
  const lines = bands.map(([, err, unit, days, gain], i) => {
    const base = baseline(Number(err), Number(gain));
    return i === 0
      ? `Measured on your data, the ${m[1]} forecast is off by ${err}%${unit ? ` a ${unit}` : ''} for days ${days}; the same hour a week earlier is off by ${base}.`
      : `For days ${days} it is off by ${err}%; the same hour a week earlier is off by ${base}.`;
  });
  return lines.join(' ');
}
