import type { DiagramCardData, DiagramState } from '../../ui/CardDiagram';
import type { Flow, FlowStep } from './queries';
import { dateTime } from '../../lib/format';

export const STEP_STATES: Record<FlowStep['state'], DiagramState> = {
  done: { label: 'Done', tone: 'done' },
  running: { label: 'Running', tone: 'running' },
  failed: { label: 'Failed', tone: 'failed' },
  waiting_for_you: { label: 'Waiting for you', tone: 'waiting' },
  not_started: { label: 'Not started', tone: 'idle' },
  skipped: { label: 'Skipped', tone: 'skipped' },
  refused: { label: 'Refused', tone: 'failed' },
};

const FAILED = /\b(\d[\d,]*) failed\b/;
const SENT = /\bSent (\d[\d,]*)/;

function readNumber(text: string, pattern: RegExp): number {
  const m = pattern.exec(text);
  return m ? Number(m[1].replace(/,/g, '')) : 0;
}

/** describeFailures says how many sends of a step failed, or nothing when none did. */
export function describeFailures(s: FlowStep): string | undefined {
  const text = s.text ?? '';
  const failed = readNumber(text, FAILED);
  if (failed === 0) return undefined;
  const sent = readNumber(text, SENT);
  if (sent === 0) return `${s.name}: all ${failed.toLocaleString('en-US')} sends failed, so nobody got this list.`;
  return `${s.name}: ${failed.toLocaleString('en-US')} of ${(failed + sent).toLocaleString('en-US')} sends failed.`;
}

/** stepState is the state a step shows: a step the server calls done is not done while it still measures or when its sends failed. */
export function stepState(s: FlowStep): DiagramState {
  if (s.state === 'skipped' && s.reason && s.reason.length <= 40) return { label: s.reason.replace(/\.$/, ''), tone: 'skipped' };
  return (s.state === 'done' ? doneState(s) : undefined) ?? STEP_STATES[s.state] ?? { label: s.state.replace(/_/g, ' '), tone: 'idle' };
}

/** doneState is the state of a done step that still measures, lost to its baseline or had failed sends. */
function doneState(s: FlowStep): DiagramState | undefined {
  const text = s.text ?? '';
  if (/^measuring\b/i.test(text)) return { label: 'Measuring', tone: 'running' };
  if (s.verdict === 'lost') return { label: 'Worse than baseline', tone: 'waiting' };
  if (readNumber(text, FAILED) === 0) return undefined;
  return readNumber(text, SENT) === 0 ? { label: 'Failed', tone: 'failed' } : { label: 'Some failed', tone: 'waiting' };
}

/** describeTrouble is the warning a flow shows above its steps when any step's sends failed. */
export function describeTrouble(f: Flow): string | undefined {
  const lines = f.steps.flatMap((s) => describeFailures(s) ?? []);
  return lines.length > 0 ? lines.join(' ') : undefined;
}

function listWords(items: string[]): string {
  return items.length < 2 ? items.join('') : `${items.slice(0, -1).join(', ')} and ${items[items.length - 1]}`;
}

const GO_LAGS = /lags map\[((?:[\w-]+:\[[\d ]*\]\s*)+)\]/g;
const GO_LAG = /([\w-]+):\[([\d ]*)\]/g;

/** plainStepText reads a step line for an owner when an older server printed it raw: a lag map reads as words, a table
 * name that lost its id reads as your data, and a person id reads as the recipe page. The server words every line
 * through its shared wording layer, so this only covers lines cached before it did. */
export function plainStepText(text: string): string {
  return text
    .replace(GO_LAGS, (_all, body: string) => {
      const bands = [...body.matchAll(GO_LAG)].map(([, days, back]) => `for days ${days.replace('-', ' to ')} the same hour ${listWords(back.trim().split(/\s+/))} days earlier`);
      return `past values (${bands.join('; ')})`;
    })
    .replace(/\bceap\.a CEAP table\b/g, 'your data table')
    .replace(/\(accept by [0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\)/g, '(accepted on the recipe page)');
}

const SOURCE_WORDS: Record<string, string> = {
  execution: 'Step Functions execution startDate and stopDate',
  job_run: 'Glue job run StartedOn and CompletedOn',
  run_record: 'the campaign run record',
  version_item: 'the version items of each load',
};

export function describeSeconds(seconds: number): string {
  if (seconds < 60) return `${Math.max(1, Math.round(seconds))} s`;
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return `${minutes} min`;
  const hours = Math.floor(minutes / 60);
  return minutes % 60 === 0 ? `${hours} h` : `${hours} h ${minutes % 60} min`;
}

export function describeUsd(usd: number): string {
  if (usd === 0) return '0 USD';
  return usd < 0.01 ? 'under 0.01 USD' : `${usd.toFixed(2)} USD`;
}

function describeAt(at: string): string {
  return dateTime(at);
}

const RESULT_WORDS: Record<string, string> = {
  succeeded: 'done', partially_succeeded: 'partly done', failed: 'failed', rejected: 'rejected', awaiting_approval: 'waits for approval',
};

function describeRunning(f: Flow, seconds = 0): string {
  return `running for ${describeSeconds(seconds)}${f.slower ? ', slower than usual' : ''}`;
}

export function describeLast(f: Flow): string | undefined {
  const r = f.lastRun;
  if (!r) return f.state === 'live' ? 'no run yet' : undefined;
  if (r.result === 'running') return describeRunning(f, r.runningSeconds);
  const done = `last ${describeAt(r.at)}, ${RESULT_WORDS[r.result] ?? r.result}${r.seconds ? ` in ${describeSeconds(r.seconds)}` : ''}`;
  return r.waitedSeconds ? `${done}, waited ${describeSeconds(r.waitedSeconds)} for approval` : done;
}

export function describeTypical(f: Flow): string | undefined {
  if (f.state === 'proposed') return f.firstSeconds ? `first run about ${describeSeconds(f.firstSeconds)}, estimate` : undefined;
  if (!f.lastRun) return undefined;
  return f.typical ? `typical ${describeSeconds(f.typical.seconds)}` : 'too few runs for a typical time';
}

export function describeCost(f: Flow): string | undefined {
  const c = f.cost;
  if (!c) return undefined;
  const label = c.source === 'job_run' ? ', measured from the job run' : '';
  const estimate = c.estimate ? ' (estimate)' : '';
  return `${describeUsd(c.perRunUsd)} a run, ${describeUsd(c.perMonthUsd)} a month${estimate}${label}`;
}

export function describeNext(f: Flow): string | undefined {
  return f.nextRun ? `next ${describeAt(f.nextRun)}` : undefined;
}

/** describeTriggers says how a flow starts as one sentence: the triggers that are on, then the ones that are off. */
export function describeTriggers(f: Flow): string {
  const lower = (w: string, i: number) => (i === 0 ? w : w.charAt(0).toLowerCase() + w.slice(1));
  const on = f.triggers.filter((t) => t.enabled).map((t, i) => lower(t.words, i));
  const off = f.triggers.filter((t) => !t.enabled).map((t) => t.words.charAt(0).toLowerCase() + t.words.slice(1));
  const parts = [on.join(' or ')];
  if (off.length > 0) parts.push(`off: ${off.join(', ')}`);
  return parts.filter(Boolean).join('; ');
}

export function describeFlow(f: Flow): string {
  const triggers = describeTriggers(f);
  return [triggers, describeLast(f), describeTypical(f), describeNext(f), describeCost(f)].filter(Boolean).join(' · ');
}

export function describeSource(f: Flow): string | undefined {
  const source = f.typical?.source ?? f.lastRun?.source;
  return source ? `Times from ${SOURCE_WORDS[source] ?? source}.` : undefined;
}

export function resolveLink(id: string, link?: string): string | undefined {
  if (!link) return undefined;
  if (link.startsWith('/')) return link;
  if (link.startsWith('#')) return `/data/${id}${link}`;
  return `/data/${id}/${link}`;
}

const SERVICE_ICONS: Record<string, string> = { stepfunctions: 'stepfunctions', glue: 'glue', eventbridge: 'eventbridge', scheduler: 'scheduler', lambda: 'lambda', run_status: 'run_status', sagemaker: 'sagemaker' };

function stepText(text?: string): string | undefined {
  if (!text) return undefined;
  if (/^measuring\b/i.test(text)) return `Still measuring: ${text.replace(/^measuring,?\s*/i, '')}.`;
  return plainStepText(text);
}

function stepLine(s: FlowStep): string {
  if (s.state === 'failed') return s.reason ?? 'This step failed.';
  if (s.state === 'waiting_for_you') return s.needs ?? 'It waits for you.';
  const time = s.typicalSeconds ? `typical ${describeSeconds(s.typicalSeconds)}` : s.lastSeconds ? `last ${describeSeconds(s.lastSeconds)}` : '';
  return [stepText(s.text), time].filter(Boolean).join(' · ');
}

export function toStepCards(id: string, f: Flow, engineer: boolean): DiagramCardData[] {
  return f.steps.map((s, i) => {
    const e = engineer ? s.engineer : undefined;
    return {
      id: `${f.id}-${i}`, title: s.name, state: stepState(s), dashed: f.state === 'proposed',
      icon: e ? SERVICE_ICONS[e.service] ?? 'gear' : s.state === 'waiting_for_you' ? 'users' : 'gear',
      line: e ? [e.resource, e.states.join(', ')].filter(Boolean).join(': ') : stepLine(s),
      badge: s.state === 'waiting_for_you' ? 'PERSON' : undefined,
      link: resolveLink(id, s.link),
    };
  });
}

/** isFolded is whether the Pipeline folds a flow away: a flow of test work, or of a recipe the recipe list hides. */
export function isFolded(f: Flow): boolean {
  return !!f.test || !!f.hidden;
}

export function describeChanges(flows: Flow[]): string {
  const parts: string[] = [];
  for (const f of flows.filter((x) => !isFolded(x))) {
    for (const s of f.steps) {
      if (s.state === 'running') parts.push(`${f.title}: ${s.name} is running.`);
      if (s.state === 'failed' || stepState(s).tone === 'failed') parts.push(`${f.title}: ${s.name} failed.`);
      if (s.state === 'waiting_for_you') parts.push(`${f.title}: ${s.name} waits for you.`);
    }
  }
  return parts.join(' ');
}

export function listWaiting(flows: Flow[]): { name: string; link?: string }[] {
  return flows.filter((f) => f.state === 'live' && !isFolded(f)).flatMap((f) => f.steps.filter((s) => s.state === 'waiting_for_you').map((s) => ({ name: s.name, link: s.link })));
}

/** flowAnchor is the page id of a flow on the Pipeline tab, so other pages can link to one flow. */
export function flowAnchor(flowId: string): string {
  return `flow-${flowId.replace(/[^A-Za-z0-9_-]/g, '-')}`;
}
