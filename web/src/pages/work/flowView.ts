import type { Flow, FlowStep } from './queries';
import { describeSeconds, describeUsd, stepState } from './flowWords';

export type FlowGroup = NonNullable<FlowStep['group']>;

/** GROUP_TITLES names each stage of a recipe flow the way an owner reads it. */
export const GROUP_TITLES: Record<FlowGroup, string> = {
  prepare: 'Prepare the data', learn: 'Learn', accept: 'Accept', score: 'Score', choose: 'Choose', send: 'Send and measure', try: 'Try a change',
};

/** FUNNEL_WORDS say what the units a block wrote are, so a funnel reads as counts of one thing moving through. */
const FUNNEL_WORDS: Record<string, string> = {
  data: 'rows read', target: 'labelled', score: 'scored', filter: 'kept', select: 'picked', arm: 'on the list', send: 'sent',
};

export interface FunnelStage { label: string; count: number; note?: string }

/** isGrouped is whether a flow's steps carry their stage, so the view can draw the stages and the funnel. */
export function isGrouped(f: Flow): boolean {
  return f.steps.some((s) => s.group);
}

function fmt(n: number): string {
  return n.toLocaleString('en-US');
}

/** setAsideNote says how many units a step set aside and why, from the step's own reasons. */
export function setAsideNote(s: FlowStep): string | undefined {
  const rejected = s.rejected ?? 0;
  if (rejected <= 0) return undefined;
  const reasons = s.reasons ?? [];
  if (reasons.length === 0) return `${fmt(rejected)} set aside`;
  return `${fmt(rejected)} set aside: ${reasons.map((r) => (reasons.length === 1 ? r.words : `${fmt(r.count)} ${r.words}`)).join('; ')}`;
}

/** funnelOf is the count funnel of a flow's newest run: each step that wrote a count names how many units it kept, a
 * step that kept the count it read folds away, and a step that set units aside says why. */
export function funnelOf(f: Flow): FunnelStage[] {
  const out: FunnelStage[] = [];
  for (const s of f.steps) {
    const stage = funnelStageOf(s);
    const last = out[out.length - 1];
    if (stage && !(last && last.count === stage.count && !stage.note)) out.push(stage);
  }
  return out;
}

/** funnelStage is the stage one finished step gives the funnel, or nothing when it wrote no count the funnel reads. */
export function funnelStageOf(s: FlowStep): FunnelStage | undefined {
  const label = s.block ? FUNNEL_WORDS[s.block] : undefined;
  if (!label || s.rowsOut === undefined || s.state !== 'done') return undefined;
  return { label, count: s.rowsOut, note: setAsideNote(s) ?? heldNote(s) };
}

/** heldNote says how many units a step added to the ones it read to hold back and measure, or nothing. */
function heldNote(s: FlowStep): string | undefined {
  const read = s.rowsIn ?? 0;
  const added = (s.rowsOut ?? 0) - read;
  return s.rowsIn !== undefined && added > 0 ? `${fmt(read)} picked + ${fmt(added)} held back to measure` : undefined;
}

export function describeStage(st: FunnelStage): string {
  return `${fmt(st.count)} ${st.label}`;
}

export interface StepGroup { group: FlowGroup; title: string; steps: FlowStep[] }

/** groupsOf folds a flow's steps into its stages, in step order. */
export function groupsOf(f: Flow): StepGroup[] {
  const out: StepGroup[] = [];
  for (const s of f.steps) {
    const g = s.group ?? 'prepare';
    const last = out[out.length - 1];
    if (last && last.group === g) last.steps.push(s);
    else out.push({ group: g, title: GROUP_TITLES[g] ?? g, steps: [s] });
  }
  return out;
}

const TONE_ORDER = ['failed', 'waiting', 'running', 'skipped', 'idle', 'done'];

/** groupTone is the state a stage shows: its worst step. */
export function groupTone(g: StepGroup): string {
  const tones = g.steps.map((s) => stepState(s).tone);
  return TONE_ORDER.find((t) => tones.includes(t as never)) ?? 'idle';
}

/** describeRows says what a step read and wrote, from its run record, or nothing when the record has no counts. */
export function describeRows(s: FlowStep): string | undefined {
  if (s.rowsIn === undefined && s.rowsOut === undefined) return undefined;
  return `${fmt(s.rowsIn ?? 0)} in, ${fmt(s.rowsOut ?? 0)} out${s.rejected ? `, ${fmt(s.rejected)} set aside` : ''}`;
}

export function describeStepTime(s: FlowStep): string | undefined {
  return s.lastSeconds ? describeSeconds(s.lastSeconds) : undefined;
}

export function describeStepCost(s: FlowStep): string | undefined {
  return s.costUsd === undefined ? undefined : describeUsd(s.costUsd);
}

/** consoleLink is the AWS console page of what ran a step, for the engineer view only: a Glue job's runs, a SageMaker
 * training job, or a Lambda function's log events filtered to the run id. */
export function consoleLink(region: string | undefined, s: FlowStep): string | undefined {
  const e = s.engineer;
  if (!region || !e?.resource) return undefined;
  if (e.service === 'glue') return `https://${region}.console.aws.amazon.com/gluestudio/home?region=${region}#/job/${encodeURIComponent(e.resource)}/runs`;
  if (e.service === 'sagemaker') return `https://${region}.console.aws.amazon.com/sagemaker/home?region=${region}#/jobs/${encodeURIComponent(e.resource)}`;
  if (e.service === 'lambda') {
    const group = encodeURIComponent(encodeURIComponent(`/aws/lambda/${e.resource}`)).replace(/%/g, '$');
    const filter = e.runId ? `$3FfilterPattern$3D${encodeURIComponent(`"${e.runId}"`).replace(/%/g, '$25')}` : '';
    return `https://${region}.console.aws.amazon.com/cloudwatch/home?region=${region}#logsV2:log-groups/log-group/${group}/log-events${filter}`;
  }
  return undefined;
}

/** historyWords is one past run in a few words: its day and its result. */
export function historyWords(h: NonNullable<Flow['history']>[number]): string {
  const day = new Date(h.at).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', timeZone: 'UTC' });
  return `${day}: ${h.words}`;
}
