import * as fs from 'fs';
import * as path from 'path';
import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { buildFlowReadStatements } from '../lib/api-access';
import { buildStacks, testConfig } from './helpers';

interface Bindings {
  machines: Record<string, { bound: string[]; hidden: string[] }>;
  names: Record<string, string[]>;
  programSchedule: string;
}

interface Definition {
  States: Record<string, { ItemProcessor?: { States: Definition['States'] }; Iterator?: { States: Definition['States'] }; Branches?: { States: Definition['States'] }[] }>;
}

const bindings: Bindings = JSON.parse(
  fs.readFileSync(path.join(__dirname, '../../services/internal/models/pipeline/testdata/bindings.json'), 'utf8'),
);
const stacks = buildStacks(new App());
const templates = Object.values(stacks).map((s) => Template.fromStack(s));

function listStates(states: Definition['States'], out: string[] = []): string[] {
  for (const [name, state] of Object.entries(states)) {
    out.push(name);
    if (state.ItemProcessor) listStates(state.ItemProcessor.States, out);
    if (state.Iterator) listStates(state.Iterator.States, out);
    for (const b of state.Branches ?? []) listStates(b.States, out);
  }
  return out;
}

function readMachine(name: string): string[] | undefined {
  for (const t of templates) {
    const found = Object.values(t.findResources('AWS::StepFunctions::StateMachine', { Properties: { StateMachineName: name } }));
    if (found.length === 0) continue;
    const raw = found[0].Properties.DefinitionString;
    const text = typeof raw === 'string' ? raw : (raw['Fn::Join'][1] as unknown[]).map((p) => (typeof p === 'string' ? p : 'REF')).join('');
    return listStates((JSON.parse(text) as Definition).States).sort();
  }
  return undefined;
}

const NAME_TYPES: Record<string, string> = { glue: 'AWS::Glue::Job', eventbridge: 'AWS::Events::Rule', scheduler: 'AWS::Scheduler::Schedule' };

function hasNamed(type: string, name: string): boolean {
  return templates.some((t) => Object.keys(t.findResources(type, { Properties: { Name: name } })).length > 0);
}

describe.each(Object.entries(bindings.machines))('machine %s', (machine, b) => {
  const states = readMachine(`ceap-test-${machine}`);

  test('exists in the stacks', () => {
    expect(states).toBeDefined();
  });

  test('holds every bound and hidden state', () => {
    const missing = [...b.bound, ...b.hidden].filter((s) => !states?.includes(s));
    expect(missing).toEqual([]);
  });

  test('draws or hides every state it has', () => {
    const undrawn = (states ?? []).filter((s) => !b.bound.includes(s) && !b.hidden.includes(s));
    expect(undrawn).toEqual([]);
  });
});

test.each(Object.entries(bindings.names).flatMap(([kind, names]) => names.map((n) => [kind, n])))('the %s %s exists', (kind, name) => {
  expect(hasNamed(NAME_TYPES[kind], `ceap-test-${name}`)).toBe(true);
});

test('program schedules come from the scheduler name helper', () => {
  expect(bindings.programSchedule).toBe('program-{program}');
});

const FLOW_READS = ['states:DescribeStateMachine', 'states:GetExecutionHistory', 'scheduler:GetSchedule', 'events:DescribeRule', 'glue:GetJobRuns'];

function flowReadsOf(roleRef: string): string[] {
  const control = Template.fromStack(stacks.control);
  const out: string[] = [];
  for (const policy of Object.values(control.findResources('AWS::IAM::Policy'))) {
    if (!JSON.stringify(policy.Properties.Roles).includes(roleRef)) continue;
    const statements = policy.Properties.PolicyDocument.Statement as { Action: string | string[] }[];
    out.push(...statements.flatMap((s) => (Array.isArray(s.Action) ? s.Action : [s.Action])).filter((a) => FLOW_READS.includes(a)));
  }
  return out;
}

test('the API role reads flows, the MCP role does not, and no flow read writes', () => {
  expect(new Set(flowReadsOf('ApiRole'))).toEqual(new Set(FLOW_READS));
  expect(flowReadsOf('McpRole')).toEqual([]);
  for (const st of buildFlowReadStatements(testConfig)) {
    const actions = st.toJSON().Action as string | string[];
    for (const a of Array.isArray(actions) ? actions : [actions]) expect(a).toMatch(/:(Describe|Get|List)/);
  }
});
