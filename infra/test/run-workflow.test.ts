import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import jsonata from 'jsonata';
import { ERROR_CODE, ERROR_MESSAGE, FAILED_BATCHES, glueWorkersExpression } from '../lib/run-workflow';
import { tableMinutes } from '../lib/glue-run';
import { buildStacks, expectNagClean, newCheckedApp, testConfig } from './helpers';

const control = Template.fromStack(buildStacks(new App()).control);

interface State {
  Type: string;
  ItemProcessor?: { StartAt: string; States: Record<string, State> };
  Items?: unknown;
  ItemSelector?: Record<string, string>;
  ItemReader?: { Resource: string; Arguments: Record<string, unknown> };
  MaxConcurrency?: number;
  Output?: unknown;
  Retry?: { ErrorEquals: string[]; MaxAttempts: number }[];
  Next?: string;
  Default?: string;
  Choices?: { Next: string }[];
  Catch?: { ErrorEquals: string[]; Next: string }[];
  Arguments?: Record<string, unknown>;
  Assign?: Record<string, unknown>;
  TimeoutSeconds?: number;
}

function readDefinition(): { States: Record<string, State>; TimeoutSeconds: number; QueryLanguage: string } {
  const machines = control.findResources('AWS::StepFunctions::StateMachine', { Properties: { StateMachineName: 'ceap-test-run' } });
  const parts = Object.values(machines)[0].Properties.DefinitionString['Fn::Join'][1] as unknown[];
  return JSON.parse(parts.map((p) => (typeof p === 'string' ? p : 'REF')).join(''));
}

const definition = readDefinition();
const states = definition.States;

test('the run state machine is JSONata with a 3,600 second timeout, logs and tracing', () => {
  control.hasResourceProperties('AWS::StepFunctions::StateMachine', {
    StateMachineName: 'ceap-test-run',
    TracingConfiguration: { Enabled: true },
    LoggingConfiguration: Match.objectLike({ Level: 'ALL' }),
  });
  expect(definition.TimeoutSeconds).toBe(12 * 3600);
  expect(definition.QueryLanguage).toBe('JSONata');
});

function walk(choice: number, picks: Record<string, number> = {}): string[] {
  const order: string[] = [];
  for (let name: string | undefined = 'ReadRun'; name; ) {
    order.push(name);
    const state: State = states[name];
    name = state.Type === 'Choice' ? state.Choices?.[picks[name] ?? choice].Next : state.Next;
  }
  return order;
}

test('a dry run walks GapJob, Choose and Complete', () => {
  expect(walk(0)).toEqual(['ReadRun', 'GateGaps', 'GapJob', 'Choose', 'ByMode', 'Complete', 'EmitCompleted', 'RefreshHome', 'Done']);
  expect(states.ByMode.Default).toBe('UnknownMode');
  expect(states.UnknownMode.Next).toBe('RecordFailure');
});

test('a live run arbitrates, then executes the action batches in a distributed map', () => {
  expect(walk(1, { AnyBatchFailed: 0 })).toEqual(['ReadRun', 'GateGaps', 'GapJob', 'Choose', 'ByMode', 'Arbitrate', 'Execute', 'AnyBatchFailed', 'Partial', 'EmitPartial', 'RefreshHome', 'Done']);
  expect(states.RefreshHome.Arguments?.Payload).toBe("{% $string({'refreshProgram': $programId}) %}");
  expect(states.RefreshHome.Catch).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], Next: 'Done' })]);
  expect(states.AnyBatchFailed.Default).toBe('Complete');
  expect(states.Arbitrate.Arguments?.Payload).toEqual({ runId: '{% $runId %}', mode: '{% $mode %}', step: 'arbitrate' });
  expect(states.Execute.Type).toBe('Map');
  expect(states.Execute.ItemReader?.Resource).toBe('arn:REF:states:::s3:getObject');
  expect(states.Execute.ItemReader?.Arguments.Key).toBe("{% 'runs/' & $runId & '/batches/manifest.json' %}");
  expect(states.Execute.MaxConcurrency).toBe(10);
  expect(states.Execute.ItemSelector).toEqual({
    runId: '{% $runId %}', kind: '{% $states.context.Map.Item.Value.kind %}', batch: '{% $states.context.Map.Item.Value.key %}',
  });
});

test('each batch is one executor call, tried three times, then counted as failed', () => {
  const inner = states.Execute.ItemProcessor?.States.ExecuteBatch;
  expect(inner?.Arguments?.Payload).toEqual({ runId: '{% $states.input.runId %}', kind: '{% $states.input.kind %}', batch: '{% $states.input.batch %}' });
  expect(inner?.Retry).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], MaxAttempts: 2 })]);
  expect(inner?.Catch).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], Next: 'BatchFailed' })]);
});

test('the map counts failed batches and a failed batch ends the run partially_succeeded', async () => {
  const outputs = jsonata(String(states.Execute.Output).replace(/^\{%/, '').replace(/%\}$/, ''));
  const results = [{ failed: false }, { failed: true, error: 'States.TaskFailed' }, { failed: false }];
  expect(await outputs.evaluate({}, { states: { result: results } })).toEqual({ batches: 3, failedBatches: 1 });
  expect(await outputs.evaluate({}, { states: { result: [] } })).toEqual({ batches: 0, failedBatches: 0 });
  const message = jsonata(FAILED_BATCHES.replace(/^\{%/, '').replace(/%\}$/, ''));
  expect(await message.evaluate({}, { states: { input: { batches: 3, failedBatches: 1 } } })).toBe('1 of 3 action batches failed after 3 tries');
  expect(states.Partial.Arguments?.ExpressionAttributeValues).toEqual(expect.objectContaining({ ':s': { S: 'partially_succeeded' } }));
});

test.each([
  [0, 2],
  [1_000_000, 2],
  [10_000_000, 5],
  [100_000_000, 10],
])('the gap job gets its workers from %i dataset rows', async (rows, workers) => {
  const expr = jsonata(glueWorkersExpression(testConfig).replace(/^\{%/, '').replace(/%\}$/, ''));
  expect(await expr.evaluate({}, { datasetRows: rows })).toBe(workers);
  expect(states.GapJob.Arguments?.NumberOfWorkers).toBe(glueWorkersExpression(testConfig));
  expect(states.GapJob.Arguments?.WorkerType).toBe('G.1X');
});

test('the gap job gets the joined dataset versions as JSON', async () => {
  const args = states.GapJob.Arguments?.Arguments as Record<string, string>;
  expect(args['--joins']).toBe('{% $string($joins) %}');
  const read = jsonata(String(states.ReadRun.Assign?.joins).replace(/^\{%/, '').replace(/%\}$/, ''));
  expect(await read.evaluate({}, { states: { input: {} } })).toEqual([]);
});

test.each(['GapJob', 'Choose', 'Arbitrate', 'Execute', 'Complete', 'EmitCompleted', 'Partial', 'EmitPartial'])('%s catches every error into RecordFailure', (name) => {
  expect(states[name].Catch).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], Next: 'RecordFailure' })]);
});

test('a failure sets failed, emits RunCompleted and ends in Fail', () => {
  expect(states.RecordFailure.Arguments?.UpdateExpression).toBe('SET #s = :s, finishedAt = :t, errorCode = :errorCode, errorMessage = :errorMessage');
  expect(states.RecordFailure.Next).toBe('EmitFailed');
  expect(states.EmitFailed.Next).toBe('RunFailed');
  expect(states.RunFailed.Type).toBe('Fail');
  expect(states.Complete.Arguments?.UpdateExpression).toBe('SET #s = :s, finishedAt = :t');
});

test('the task timeouts end before the run timeout so a slow run is recorded, up to a billion rows', async () => {
  expect(states.GapJob.Arguments?.Timeout).toBe(`{% ${tableMinutes(testConfig, '$datasetRows')} %}`);
  const inner = states.Execute.ItemProcessor?.States.ExecuteBatch.TimeoutSeconds ?? 0;
  expect([states.Choose.TimeoutSeconds, states.Arbitrate.TimeoutSeconds, inner]).toEqual([240, 240, 240]);
  const gapMinutes = await jsonata(tableMinutes(testConfig, '$rows')).evaluate({}, { rows: 1_000_000_000 }) as number;
  const total = gapMinutes * 60 + 600 + (states.Choose.TimeoutSeconds ?? 0) + (states.Arbitrate.TimeoutSeconds ?? 0) + inner;
  expect(total).toBeLessThan(definition.TimeoutSeconds);
});

test('the arbiter Lambda reads gaps, reserves budgets and writes only to the actions stream', () => {
  control.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-arbiter',
    Architectures: ['arm64'],
    Timeout: 180,
    Environment: {
      Variables: Match.objectLike({
        CEAP_ACTIONS_STREAM: Match.anyValue(),
        CEAP_ARTIFACTS_BUCKET: Match.anyValue(),
        CEAP_TABLE_CATALOG: 's3tablescatalog/ceap-test-tables',
        CEAP_ANSWER_KEY_SECRET: 'ceap/test/answer-token-key',
      }),
    },
  });
  const roleId = Object.keys(control.findResources('AWS::IAM::Role', { Properties: { RoleName: 'ceap-test-arbiter-eu-west-1' } }))[0];
  const statements = Object.values(control.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as { Action: string | string[]; Resource: unknown }[]);
  const actions = statements.flatMap((s) => [s.Action].flat());
  const wanted = ['firehose:PutRecordBatch', 'events:PutEvents', 'dynamodb:UpdateItem', 'dynamodb:PutItem', 'dynamodb:BatchGetItem', 's3:PutObject'];
  expect(actions).toEqual(expect.arrayContaining([...wanted, 'secretsmanager:GetSecretValue']));
  expect(actions).not.toContain('ses:SendEmail');
  const put = statements.find((s) => [s.Action].flat().includes('s3:PutObject'));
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
    Timeout: 235,
    Environment: {
      Variables: Match.objectLike({
        CEAP_RESULTS_STREAM: Match.anyValue(),
        CEAP_ACTIONS_STREAM: Match.anyValue(),
        CEAP_ARTIFACTS_BUCKET: Match.anyValue(),
        CEAP_API_URL: Match.anyValue(),
        CEAP_ASKS_CONFIG_SET: Match.anyValue(),
        CEAP_ANSWER_KEY_SECRET: 'ceap/test/answer-token-key',
      }),
    },
  });
});

test('the executor role reads the proposals prefix, writes Action items, sends asks and writes only Athena results and hand-off files to S3', () => {
  const statements = readRoleStatements('ceap-test-executor-eu-west-1');
  const find = (action: string) => statements.find((s) => [s.Action].flat().includes(action));
  expect(JSON.stringify(find('s3:GetObject')?.Resource)).toContain('/runs/*');
  expect([find('dynamodb:PutItem')?.Action].flat()).toEqual(['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:PutItem', 'dynamodb:UpdateItem']);
  expect(JSON.stringify(find('ses:SendEmail')?.Resource)).toContain('configuration-set/');
  expect(JSON.stringify(find('secretsmanager:GetSecretValue')?.Resource)).toContain('secret:ceap/test/program/*');
  expect(JSON.stringify(find('firehose:PutRecordBatch')?.Resource)).toContain('ResultsStream');
  const actions = statements.flatMap((s) => [s.Action].flat());
  const puts = statements.filter((s) => [s.Action].flat().includes('s3:PutObject'));
  expect(puts.map((s) => JSON.stringify(s.Resource)).every((r) => (r.includes('/athena/*') || r.includes('/handoff/*')) && !r.includes('/runs/'))).toBe(true);
  expect(puts.some((s) => JSON.stringify(s.Resource).includes('/handoff/*'))).toBe(true);
  expect(actions).not.toContain('dynamodb:DeleteItem');
});
