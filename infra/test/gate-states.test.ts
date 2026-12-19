import { App, Stack } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import jsonata from 'jsonata';
import { skippedReason } from '../lib/checks-workflow';
import { GATE_PREFIX } from '../lib/gate-state';
import { IMPORT_FAILURE_REASON } from '../lib/import-workflow';
import { FAILURE_REASON } from '../lib/ingest-workflow';
import { buildStacks } from './helpers';

interface State {
  Type: string;
  Resource?: string;
  Next?: string;
  Default?: string;
  Choices?: { Next: string }[];
  Catch?: { Next: string }[];
  Arguments?: Record<string, unknown>;
  ItemProcessor?: Machine;
  Iterator?: Machine;
  Branches?: Machine[];
}

interface Machine {
  StartAt: string;
  States: Record<string, State>;
}

const stacks = buildStacks(new App());

function readMachines(stack: Stack): Record<string, Machine> {
  const out: Record<string, Machine> = {};
  for (const m of Object.values(Template.fromStack(stack).findResources('AWS::StepFunctions::StateMachine'))) {
    const raw = m.Properties.DefinitionString;
    const text = typeof raw === 'string' ? raw : (raw['Fn::Join'][1] as unknown[]).map((p) => (typeof p === 'string' ? p : 'REF')).join('');
    out[String(m.Properties.StateMachineName)] = JSON.parse(text);
  }
  return out;
}

const machines = { ...readMachines(stacks.control), ...readMachines(stacks.ml) };

function isHeavy(state: State): boolean {
  if (state.Resource?.includes('glue:startJobRun') || state.Resource?.includes('heavy-query')) {
    return true;
  }
  const child = state.ItemProcessor ?? state.Iterator;
  return state.Type === 'Map' && child !== undefined && JSON.stringify(child).includes("'op': 'copy'");
}

function targets(state: State): string[] {
  return [state.Next, state.Default, ...(state.Choices ?? []).map((c) => c.Next), ...(state.Catch ?? []).map((c) => c.Next)].filter((n): n is string => !!n);
}

// ungated lists every heavy state with a predecessor, or a start, that is not a gate state; it walks nested machines too.
function predecessors(m: Machine): Record<string, string[]> {
  const before: Record<string, string[]> = {};
  for (const [name, state] of Object.entries(m.States)) {
    targets(state).forEach((t) => (before[t] = [...(before[t] ?? []), name]));
  }
  return before;
}

function isGate(m: Machine, name: string): boolean {
  return name.startsWith(GATE_PREFIX) && !!m.States[name].Resource?.includes('lambda:invoke');
}

// UPFRONT are machines whose one gate Map reserves every Glue run before the first starts, one reservation per run.
const UPFRONT: Record<string, string[]> = {
  'ceap-test-understand-with-models': ['BuildProfiles', 'BuildFamilyProfiles', 'RunForecast', 'RunSegments', 'RunAnomalies', 'RunChanges'],
};

function upfront(path: string, name: string): boolean {
  return (UPFRONT[path.split('/')[0]] ?? []).includes(name);
}

function ungated(m: Machine, path: string): string[] {
  const before = predecessors(m);
  const nested = Object.entries(m.States).flatMap(([name, s]) =>
    [s.ItemProcessor, s.Iterator, ...(s.Branches ?? [])].filter((c): c is Machine => !!c).flatMap((c) => ungated(c, `${path}/${name}`)));
  const open = Object.entries(m.States)
    .filter(([name, s]) => isHeavy(s) && !upfront(path, name) && (m.StartAt === name || !(before[name] ?? []).length || !(before[name] ?? []).every((p) => isGate(m, p))))
    .map(([name]) => `${path}/${name} after ${(before[name] ?? []).join(', ') || 'start'}`);
  return [...nested, ...open];
}

test('every Glue, copy map and heavy query state of every state machine has a gate state just before it', () => {
  const heavy = Object.entries(machines).flatMap(([name, m]) => Object.entries(m.States).filter(([, s]) => isHeavy(s)).map(([id]) => `${name}/${id}`));
  expect(heavy).toEqual(expect.arrayContaining([
    'ceap-test-ingest/RunIngest', 'ceap-test-ingest/RunProfile', 'ceap-test-ingest/RunChecks', 'ceap-test-ingest/RunAnomaly',
    'ceap-test-checks/RunChecks', 'ceap-test-checks/RunAnomaly', 'ceap-test-import/Copy', 'ceap-test-run/GapJob',
    'ceap-test-train/Features', 'ceap-test-train/Train',
  ]));
  expect(Object.entries(machines).flatMap(([name, m]) => ungated(m, name))).toEqual([]);
});

test('the walk finds a Glue state with no gate', () => {
  const bad: Machine = { StartAt: 'A', States: { A: { Type: 'Pass', Next: 'Run' }, Run: { Type: 'Task', Resource: 'arn:aws:states:::glue:startJobRun.sync', End: true } as State } };
  expect(ungated(bad, 'bad')).toEqual(['bad/Run after A']);
});

test('only the heavy query runner may start queries in the heavy workgroup, and the interactive workgroup keeps 1 GiB', () => {
  const starters: string[] = [];
  for (const stack of [stacks.control, stacks.data, stacks.ml, stacks.foundation]) {
    for (const [id, policy] of Object.entries(Template.fromStack(stack).findResources('AWS::IAM::Policy'))) {
      const statements = policy.Properties.PolicyDocument.Statement as { Action: string | string[]; Resource: unknown }[];
      const starts = statements.some((st) => [st.Action].flat().some((a) => a === 'athena:StartQueryExecution' || a === 'athena:*') && JSON.stringify(st.Resource).includes('workgroup/ceap-test-heavy'));
      if (starts) {
        starters.push(id);
      }
    }
  }
  expect(starters).toHaveLength(1);
  expect(starters[0]).toMatch(/^HeavyQueryRole/);
  const data = Template.fromStack(stacks.data);
  data.hasResourceProperties('AWS::Athena::WorkGroup', { Name: 'ceap-test-heavy', WorkGroupConfiguration: Match.objectLike({ BytesScannedCutoffPerQuery: 200 * 1024 ** 3 }) });
  data.hasResourceProperties('AWS::Athena::WorkGroup', { Name: 'ceap-test', WorkGroupConfiguration: Match.objectLike({ BytesScannedCutoffPerQuery: 1024 ** 3 }) });
  Template.fromStack(stacks.control).hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-heavy-query',
    Environment: { Variables: Match.objectLike({ CEAP_HEAVY_WORKGROUP: 'ceap-test-heavy', CEAP_DATA_JOBS_USD: '20' }) },
  });
});

test('each gated Glue run carries its reservation and the run size the gate reserved', () => {
  const ingest = machines['ceap-test-ingest'].States;
  const run = ingest.RunIngest.Arguments as { Arguments: Record<string, string>; NumberOfWorkers: number; Timeout: number; WorkerType: string };
  const gate = (ingest.GateIngest.Arguments as { Payload: Record<string, unknown> }).Payload;
  expect(run.Arguments['--reservation']).toBe('{% $reservation %}');
  expect(run.Arguments['--cost_step']).toBe('ingest');
  expect([gate.workers, gate.workerType, gate.timeoutMinutes]).toEqual([run.NumberOfWorkers, run.WorkerType, run.Timeout]);
  expect(ingest.GateIngest.Catch?.[0].Next).toBe('RecordFailure');
  expect(machines['ceap-test-checks'].States.GateChecks.Catch?.[0].Next).toBe('RecordChecksSkipped');
  const copyGate = machines['ceap-test-import'].States.GateCopy;
  expect((copyGate.Arguments as { Payload: Record<string, unknown> }).Payload.usd).toBe('{% $copyUsd %}');
  expect(machines['ceap-test-import'].States.Complete.Next).toBe('SettleCopy');
});

test.each([
  [IMPORT_FAILURE_REASON, '{"errorMessage":"copy did not start: the Data jobs budget of Fraud is reached","errorType":"BudgetRefused"}', 'copy did not start: the Data jobs budget of Fraud is reached'],
  [FAILURE_REASON, '{"errorMessage":"ingest did not start: over","errorType":"BudgetRefused"}', 'ingest did not start: over'],
  [IMPORT_FAILURE_REASON, 'plain', 'States.TaskFailed: plain'],
])('a refused step writes the gate message as the reason', async (reason, cause, want) => {
  const expression = reason.replace(/^\{%/, '').replace(/%\}$/, '');
  const error = cause === 'plain' ? 'States.TaskFailed' : 'BudgetRefused';
  const bindings = { states: { input: { Error: error, Cause: cause } }, parse: (text: string) => JSON.parse(text) };
  expect(await jsonata(expression).evaluate({}, bindings)).toBe(want);
});

test.each([
  ['BudgetRefused', '{"errorMessage":"checks did not start: over","errorType":"BudgetRefused"}', 'checks did not start: over'],
  ['Glue.ConcurrentRunsExceededException', 'busy', 'the checks did not run: Glue.ConcurrentRunsExceededException: busy'],
])('a skipped check says why: %s', async (error, cause, want) => {
  const expression = skippedReason('the checks').replace(/^\{%/, '').replace(/%\}$/, '');
  const bindings = { states: { input: { Error: error, Cause: cause } }, parse: (text: string) => JSON.parse(text) };
  expect(await jsonata(expression).evaluate({}, bindings)).toBe(want);
});
