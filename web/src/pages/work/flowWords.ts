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
};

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

export function describeFlow(f: Flow): string {
  const triggers = f.triggers.map((t) => (t.enabled ? t.words : `${t.words} (off)`)).join(', or ');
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

const SERVICE_ICONS: Record<string, string> = { stepfunctions: 'stepfunctions', glue: 'glue', eventbridge: 'eventbridge', scheduler: 'scheduler', lambda: 'lambda', run_status: 'run_status' };

function stepLine(s: FlowStep): string {
  if (s.state === 'failed') return s.reason ?? 'This step failed.';
  if (s.state === 'waiting_for_you') return s.needs ?? 'It waits for you.';
  const time = s.typicalSeconds ? `typical ${describeSeconds(s.typicalSeconds)}` : s.lastSeconds ? `last ${describeSeconds(s.lastSeconds)}` : '';
  return [s.text, time].filter(Boolean).join(' · ');
}

export function toStepCards(id: string, f: Flow, engineer: boolean): DiagramCardData[] {
  return f.steps.map((s, i) => {
    const e = engineer ? s.engineer : undefined;
    return {
      id: `${f.id}-${i}`, title: s.name, state: STEP_STATES[s.state], dashed: f.state === 'proposed',
      icon: e ? SERVICE_ICONS[e.service] ?? 'gear' : s.state === 'waiting_for_you' ? 'users' : 'gear',
      line: e ? [e.resource, e.states.join(', ')].filter(Boolean).join(': ') : stepLine(s),
      badge: s.state === 'waiting_for_you' ? 'PERSON' : undefined,
      link: resolveLink(id, s.link),
    };
  });
}

export function describeChanges(flows: Flow[]): string {
  const parts: string[] = [];
  for (const f of flows) {
    for (const s of f.steps) {
      if (s.state === 'running') parts.push(`${f.title}: ${s.name} is running.`);
      if (s.state === 'failed') parts.push(`${f.title}: ${s.name} failed.`);
      if (s.state === 'waiting_for_you') parts.push(`${f.title}: ${s.name} waits for you.`);
    }
  }
  return parts.join(' ');
}

export function listWaiting(flows: Flow[]): { name: string; link?: string }[] {
  return flows.filter((f) => f.state === 'live').flatMap((f) => f.steps.filter((s) => s.state === 'waiting_for_you').map((s) => ({ name: s.name, link: s.link })));
}

/** flowAnchor is the page id of a flow on the Pipeline tab, so other pages can link to one flow. */
export function flowAnchor(flowId: string): string {
  return `flow-${flowId.replace(/[^A-Za-z0-9_-]/g, '-')}`;
}
