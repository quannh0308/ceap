export interface ActionSpec {
  kind: string;
  who?: string;
  channel?: string;
  method?: string;
  format?: string;
  min_confidence?: number;
  job?: string;
  server?: string;
  tool?: string;
  mode?: string;
  arguments?: Record<string, string>;
}

export interface GoalSpec {
  title?: string;
  subject?: string;
  success?: string;
  holdout?: number;
  actions?: ActionSpec[];
  arbitration?: { budget?: Record<string, number> };
}

const SUCCESS: Record<string, string> = {
  description_present_and_correct: 'should have a description',
  answered: 'should get an answer',
  loss_vs_holdout: 'should be checked for fraud',
  time_to_fix: 'should load in full',
};

const BUDGETS: Record<string, (n: number) => string> = {
  asks_per_owner_per_day: (n) => `at most ${n} asks a day`,
  asks_per_person_per_day: (n) => `at most ${n} ${n === 1 ? 'ask' : 'asks'} per person a day`,
  holds_per_day: (n) => `at most ${n} holds a day`,
  job_reruns_per_day: (n) => `at most ${n} reruns a day`,
  job_reruns_concurrent: (n) => `${n} reruns at a time`,
};

const ACTIONS: Record<string, (a: ActionSpec) => string> = {
  auto_fill: (a) => (a.min_confidence === undefined ? 'fill it from matching rows' : 'fill it from matching rows when confident'),
  ask: (a) => `ask the ${(a.who ?? 'owner').replaceAll('_', ' ')}`,
  hold: () => 'hold it',
  fix: (a) => `rerun the job ${a.job ?? ''}`.trim(),
  route: (a) => `send it to ${a.server ?? nameMode(a.mode)}${a.tool ? ` as ${a.tool.replaceAll('_', ' ')}` : ''}`,
  guidance: (a) => `send a timed guidance message to ${nameMode(a.mode)}`,
};

function nameMode(mode?: string): string {
  return !mode || mode === 'webhook' ? 'your webhook' : mode;
}

export function describeAction(a: ActionSpec): string {
  return ACTIONS[a.kind]?.(a) ?? a.kind;
}

export function describeBudget(name: string, n: number): string {
  return BUDGETS[name]?.(n) ?? `${name.replaceAll('_', ' ')} ${n}`;
}

function describeSuccess(spec: GoalSpec): string {
  const subject = (spec.subject ?? 'row').replaceAll('_', ' ');
  const success = SUCCESS[spec.success ?? ''] ?? `should meet ${spec.success ?? 'the goal'}`;
  return `Every ${subject} ${success}`;
}

function describeLimits(spec: GoalSpec): string[] {
  const budgets = Object.entries(spec.arbitration?.budget ?? {}).map(([name, n]) => describeBudget(name, n));
  const holdout = spec.holdout === undefined ? [] : [`${Math.round(spec.holdout * 100)}% kept as a control group`];
  return [...budgets, ...holdout];
}

export function describeGoal(spec: GoalSpec): string {
  const actions = (spec.actions ?? []).map(describeAction).join(', else ');
  const tail = [actions, ...describeLimits(spec)].filter((p) => p !== '').join(', ');
  return `${describeSuccess(spec)}${tail ? `; ${tail}` : ''}.`;
}

export function readActionKinds(spec: GoalSpec): string[] {
  return [...new Set((spec.actions ?? []).map((a) => a.kind))];
}
