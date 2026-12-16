import { App, Stack } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { GATE_PREFIX } from '../lib/gate-state';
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

function ungated(m: Machine, path: string): string[] {
  const before = predecessors(m);
  const nested = Object.entries(m.States).flatMap(([name, s]) =>
    [s.ItemProcessor, s.Iterator, ...(s.Branches ?? [])].filter((c): c is Machine => !!c).flatMap((c) => ungated(c, `${path}/${name}`)));
  const open = Object.entries(m.States)
    .filter(([name, s]) => isHeavy(s) && (m.StartAt === name || !(before[name] ?? []).length || !(before[name] ?? []).every((p) => isGate(m, p))))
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
