import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import jsonata from 'jsonata';
import { ERROR_CODE, ERROR_MESSAGE } from '../lib/run-workflow';
import { buildStacks, expectNagClean, newCheckedApp } from './helpers';

const control = Template.fromStack(buildStacks(new App()).control);

interface State {
  Type: string;
  Next?: string;
  Default?: string;
  Choices?: { Next: string }[];
  Catch?: { ErrorEquals: string[]; Next: string }[];
  Arguments?: Record<string, unknown>;
  TimeoutSeconds?: number;
}

function readDefinition(): { States: Record<string, State>; TimeoutSeconds: number; QueryLanguage: string } {
  const machines = control.findResources('AWS::StepFunctions::StateMachine', { Properties: { StateMachineName: 'ceap-test-run' } });
  const parts = Object.values(machines)[0].Properties.DefinitionString['Fn::Join'][1] as unknown[];
  return JSON.parse(parts.map((p) => (typeof p === 'string' ? p : 'REF')).join(''));
}

const definition = readDefinition();
const states = definition.States;

test('the run state machine is JSONata with a 1,800 second timeout, logs and tracing', () => {
  control.hasResourceProperties('AWS::StepFunctions::StateMachine', {
    StateMachineName: 'ceap-test-run',
    TracingConfiguration: { Enabled: true },
    LoggingConfiguration: Match.objectLike({ Level: 'ALL' }),
  });
  expect(definition.TimeoutSeconds).toBe(1800);
  expect(definition.QueryLanguage).toBe('JSONata');
});

function walk(choice: number): string[] {
  const order: string[] = [];
  for (let name: string | undefined = 'ReadRun'; name; ) {
    order.push(name);
    const state: State = states[name];
    name = state.Type === 'Choice' ? state.Choices?.[choice].Next : state.Next;
  }
  return order;
}

test('a dry run walks GapJob, Choose and Complete', () => {
  expect(walk(0)).toEqual(['ReadRun', 'GapJob', 'Choose', 'ByMode', 'Complete', 'EmitCompleted', 'Done']);
  expect(states.ByMode.Default).toBe('UnknownMode');
  expect(states.UnknownMode.Next).toBe('RecordFailure');
});

test('a live run runs Execute for auto_fill after the choice on mode', () => {
  expect(walk(1)).toEqual(['ReadRun', 'GapJob', 'Choose', 'ByMode', 'Execute', 'Complete', 'EmitCompleted', 'Done']);
  expect(states.Execute.Arguments?.Payload).toEqual({ runId: '{% $runId %}', kind: 'auto_fill' });
});

test.each(['GapJob', 'Choose', 'Execute', 'Complete', 'EmitCompleted'])('%s catches every error into RecordFailure', (name) => {
  expect(states[name].Catch).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], Next: 'RecordFailure' })]);
});

test('a failure sets failed, emits RunCompleted and ends in Fail', () => {
  expect(states.RecordFailure.Arguments?.UpdateExpression).toBe('SET #s = :s, finishedAt = :t, errorCode = :errorCode, errorMessage = :errorMessage');
  expect(states.RecordFailure.Next).toBe('EmitFailed');
  expect(states.EmitFailed.Next).toBe('RunFailed');
  expect(states.RunFailed.Type).toBe('Fail');
  expect(states.Complete.Arguments?.UpdateExpression).toBe('SET #s = :s, finishedAt = :t');
});

test('the task timeouts end before the run timeout so a slow run is recorded', () => {
  expect(states.GapJob.Arguments?.Timeout).toBe(25);
  const total = 25 * 60 + (states.Choose.TimeoutSeconds ?? 0) + (states.Execute.TimeoutSeconds ?? 0);
  expect(total).toBeLessThan(1800);
});

test('the arbiter Lambda reads gaps and writes only to the actions stream', () => {
  control.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-arbiter',
    Architectures: ['arm64'],
    Timeout: 180,
    Environment: {
      Variables: Match.objectLike({
        CEAP_ACTIONS_STREAM: Match.anyValue(),
        CEAP_ARTIFACTS_BUCKET: Match.anyValue(),
        CEAP_TABLE_CATALOG: 's3tablescatalog/ceap-test-tables',
      }),
    },
  });
  const roleId = Object.keys(control.findResources('AWS::IAM::Role', { Properties: { RoleName: 'ceap-test-arbiter-eu-west-1' } }))[0];
  const statements = Object.values(control.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as { Action: string | string[]; Resource: unknown }[]);
  const actions = statements.flatMap((s) => [s.Action].flat());
  expect(actions).toEqual(expect.arrayContaining(['firehose:PutRecordBatch', 'events:PutEvents', 'dynamodb:UpdateItem', 's3:PutObject']));
  expect(actions).not.toContain('dynamodb:PutItem');
  const put = statements.find((s) => s.Action === 's3:PutObject');
  expect(JSON.stringify(put?.Resource)).toContain('/runs/*');
});

test('the control stack with the run workflow passes cdk-nag', () => {
  const app = newCheckedApp();
  buildStacks(app);
  expectNagClean(app);
});

const glueCause = JSON.stringify({ JobRunState: 'FAILED', ErrorMessage: 'GapError: bad_gap_output: the SQL output has no subject column' });
const fieldCause = JSON.stringify({ errorType: 'wrapError', errorMessage: 'estimate auto_fill for run X: field "colour" of dataset d: unknown_field: estimate_failed' });
const missingCase = { Error: 'wrapError', Cause: JSON.stringify({ errorMessage: 'auto_fill proposals of run X: proposals_missing' }) };
const lambdaCause = JSON.stringify({ errorType: 'wrapError', errorMessage: 'run X has 100001 eligible gaps, more than 100000: too_many_gaps' });

test.each([
  [{ Error: 'States.TaskFailed', Cause: glueCause }, 'bad_gap_output', 'GapError: bad_gap_output: the SQL output has no subject column'],
  [{ Error: 'wrapError', Cause: lambdaCause }, 'too_many_gaps', 'run X has 100001 eligible gaps, more than 100000: too_many_gaps'],
  [{ Error: 'wrapError', Cause: fieldCause }, 'unknown_field', 'estimate auto_fill for run X: field "colour" of dataset d: unknown_field: estimate_failed'],
  [{ Error: 'States.Timeout' }, 'timeout', 'States.Timeout'],
  [{ Error: 'Sandbox.Timedout', Cause: 'Task timed out' }, 'timeout', 'Sandbox.Timedout: Task timed out'],
  [{ Error: 'UnknownMode', Cause: 'mode replay is not dry_run or live' }, 'run_failed', 'UnknownMode: mode replay is not dry_run or live'],
  [missingCase, 'proposals_missing', 'auto_fill proposals of run X: proposals_missing'],
])('the failure code and message come from the error', async (input, code, message) => {
  const evaluate = (text: string) => jsonata(text.replace(/^\{%/, '').replace(/%\}$/, '')).evaluate({}, { states: { input }, parse: (t: string) => JSON.parse(t) });
  expect(await evaluate(ERROR_CODE)).toBe(code);
  expect(await evaluate(ERROR_MESSAGE)).toBe(message);
});

function readRoleStatements(roleName: string): { Action: string | string[]; Resource: unknown }[] {
  const roleId = Object.keys(control.findResources('AWS::IAM::Role', { Properties: { RoleName: roleName } }))[0];
  return Object.values(control.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as { Action: string | string[]; Resource: unknown }[]);
}

test('the executor Lambda gets the streams, the bucket and the table in its environment', () => {
  control.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-executor',
    Architectures: ['arm64'],
    Timeout: 50,
    Environment: {
      Variables: Match.objectLike({ CEAP_RESULTS_STREAM: Match.anyValue(), CEAP_ACTIONS_STREAM: Match.anyValue(), CEAP_ARTIFACTS_BUCKET: Match.anyValue() }),
    },
  });
});

test('the executor role reads the proposals prefix, writes Action items and puts to the results stream', () => {
  const statements = readRoleStatements('ceap-test-executor-eu-west-1');
  const find = (action: string) => statements.find((s) => [s.Action].flat().includes(action));
  expect(JSON.stringify(find('s3:GetObject')?.Resource)).toContain('/runs/*');
  expect([find('dynamodb:PutItem')?.Action].flat()).toEqual(['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:PutItem']);
  expect(JSON.stringify(find('firehose:PutRecordBatch')?.Resource)).toContain('ResultsStream');
  const actions = statements.flatMap((s) => [s.Action].flat());
  expect(actions).not.toContain('s3:PutObject');
  expect(actions).not.toContain('dynamodb:DeleteItem');
});
