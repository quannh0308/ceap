import { App, Stack } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

interface State {
  Type: string;
  Resource?: string;
  Arguments?: { Arguments?: Record<string, string>; Key?: unknown };
  Assign?: Record<string, string>;
}

const stacks = buildStacks(new App());

function readMachines(stack: Stack): Record<string, { States: Record<string, State> }> {
  const out: Record<string, { States: Record<string, State> }> = {};
  for (const m of Object.values(Template.fromStack(stack).findResources('AWS::StepFunctions::StateMachine'))) {
    const raw = m.Properties.DefinitionString;
    const text = typeof raw === 'string' ? raw : (raw['Fn::Join'][1] as unknown[]).map((p) => (typeof p === 'string' ? p : 'REF')).join('');
    out[String(m.Properties.StateMachineName)] = JSON.parse(text);
  }
  return out;
}

const machines = { ...readMachines(stacks.control), ...readMachines(stacks.ml) };

test.each(['ceap-test-ingest', 'ceap-test-run', 'ceap-test-train'])('every Glue step of %s carries --unit', (name) => {
  const states = Object.entries(machines[name].States).filter(([, s]) => s.Resource?.includes('glue:startJobRun'));
  expect(states.length).toBeGreaterThan(0);
  for (const [id, s] of states) {
    expect([id, s.Arguments?.Arguments?.['--unit']]).toEqual([id, '{% $unit %}']);
  }
});

test.each([
  ['ceap-test-ingest', "'DATASET#' & $id"],
  ['ceap-test-train', "'PROGRAM#' & $spec.program"],
])('%s reads the unit from the owner item, and the root unit when there is none', (name, pk) => {
  const read = machines[name].States.ReadOwnerUnit;
  expect(read.Resource).toContain('dynamodb:getItem');
  expect(JSON.stringify(read.Arguments?.Key)).toContain(pk);
  expect(read.Assign?.unit).toBe("{% $exists($states.result.Item.unit) ? $states.result.Item.unit.S : 'u_root' %}");
});

test('the run machine takes the unit the API puts in its input', () => {
  const states = Object.values(machines['ceap-test-run'].States);
  expect(states.some((s) => s.Assign?.unit === "{% $exists($states.input.unit) ? $states.input.unit : 'u_root' %}")).toBe(true);
});

test('the train machine writes the model owner once, on the program unit, and goes on when it exists', () => {
  const states = machines['ceap-test-train'].States as Record<string, State & { Next?: string; Catch?: { ErrorEquals: string[]; Next: string }[] }>;
  const own = states.OwnModel;
  const args = own.Arguments as unknown as { ConditionExpression: string; Item: string };
  expect(own.Resource).toContain('dynamodb:putItem');
  expect(args.ConditionExpression).toBe('attribute_not_exists(pk)');
  expect(args.Item).toContain("'sk': {'S': 'OWNER'}");
  expect(args.Item).toContain("'unit': {'S': $unit}");
  expect(own.Next).toBe('GateFeatures');
  expect(own.Catch).toEqual([{ ErrorEquals: ['DynamoDb.ConditionalCheckFailedException'], Next: 'GateFeatures' }]);
  expect(states.NextVersion.Next).toBe('ReadDatasetRows');
  expect(states.ReadDatasetRows.Next).toBe('OwnModel');
});
