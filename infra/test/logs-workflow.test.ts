import { App, Stack } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as s3 from 'aws-cdk-lib/aws-s3';
import { RemovalPolicy } from 'aws-cdk-lib';
import { LogsWorkflow, buildLogsDefinition } from '../lib/logs-workflow';
import { env, fakeApiAsset, testConfig } from './helpers';

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type State = Record<string, any>;

function build(): { template: Template; definition: State } {
  const stack = new Stack(new App(), 'Logs', { env });
  const key = new kms.Key(stack, 'Key');
  const table = new dynamodb.TableV2(stack, 'Table', { partitionKey: { name: 'pk', type: dynamodb.AttributeType.STRING }, sortKey: { name: 'sk', type: dynamodb.AttributeType.STRING } });
  const landing = new s3.Bucket(stack, 'Landing');
  const code = lambda.Code.fromAsset(fakeApiAsset());
  const fn = (id: string) => new lambda.Function(stack, id, { runtime: lambda.Runtime.PROVIDED_AL2023, handler: 'bootstrap', code });
  new LogsWorkflow(stack, 'Runs', { config: testConfig, key, table, landing, copierCode: code, copier: fn('Copier'), gate: fn('Gate'), removalPolicy: RemovalPolicy.DESTROY });
  const definition = buildLogsDefinition(testConfig, { table, landing }, { copier: 'copier', logwork: 'logwork', gate: 'gate' });
  return { template: Template.fromStack(stack), definition };
}

const { template, definition } = build();
const states = definition.States as Record<string, State>;

test('the unpack and commit Lambda runs as the ingest role with 10 GB of disk', () => {
  const fns = template.findResources('AWS::Lambda::Function', { Properties: { FunctionName: 'ceap-test-logwork' } });
  const [fn] = Object.values(fns) as State[];
  expect(fn.Properties.EphemeralStorage).toEqual({ Size: 10240 });
  expect(fn.Properties.Timeout).toBe(900);
  expect(JSON.stringify(fn.Properties.Role)).toContain('ceap-test-glue-ingest');
});

test('a gate state comes right before every Glue run, the copy and the unpack step', () => {
  const next = (name: string) => Object.entries(states).filter(([, s]) => s.Next === name).map(([k]) => k);
  for (const [name, state] of Object.entries(states)) {
    const glue = state.Resource === 'arn:aws:states:::glue:startJobRun.sync';
    if (glue || name === 'Unpack' || name === 'Copy') {
      expect(next(name).every((from) => from.startsWith('Gate'))).toBe(true);
      expect(next(name).length).toBeGreaterThan(0);
    }
  }
});

test('with logs.flex the log job runs as Flex and its gates price it so', () => {
  const flex = { ...testConfig, logs: { ...testConfig.logs, flex: true } };
  const run = buildLogsDefinition(flex, { table: {} as dynamodb.ITableV2, landing: { bucketName: 'l' } as s3.IBucket }, { copier: 'c', logwork: 'w', gate: 'g' }).States as Record<string, State>;
  for (const name of ['RunLogs', 'RunSecond']) {
    expect(run[name].Arguments.ExecutionClass).toBe('FLEX');
    expect(states[name].Arguments.ExecutionClass).toBeUndefined();
  }
  expect([run.GateLogs.Arguments.Payload.executionClass, run.GateSecond.Arguments.Payload.executionClass]).toEqual(['FLEX', 'FLEX']);
});

test('a rerun of an older run keeps the dataset run count', () => {
  expect(states.RecordRun.Arguments.ConditionExpression).toBe('attribute_exists(pk) AND (attribute_not_exists(runs) OR runs < :r)');
  expect(states.RecordRun.Catch[0]).toEqual(expect.objectContaining({ ErrorEquals: ['DynamoDb.ConditionalCheckFailedException'], Next: 'EndRun' }));
  expect([states.RecordRun.Next, states.EndRun.Next]).toEqual(['EndRun', 'PickAttention']);
  expect(states.EndRun.Arguments.UpdateExpression).toBe('SET updatedAt = :t REMOVE runNow');
});

test('a run with no new files ends before any copy or Glue state', () => {
  expect(states.PickNoFiles.Choices[0]).toEqual({ Condition: '{% $listing.objects = 0 %}', Next: 'NoNewFiles' });
  expect(states.NoNewFiles.Type).toBe('Succeed');
});

test('the run ingests with the logs input, then commits the ledger, and a refused second pass still ingests', () => {
  expect(states.StartIngest.Resource).toBe('arn:aws:states:::states:startExecution.sync:2');
  expect(states.StartIngest.Arguments.Input).toContain("'logs'");
  expect(states.StartIngest.Next).toBe('Commit');
  expect(states.GateSecond.Catch[0].Next).toBe('RecordSecondSkipped');
  expect(states.RecordSecondSkipped.Next).toBe('StartIngest');
  expect(states.Commit.Arguments.Payload).toContain('logcommit');
});

test('a failed run keeps a READY version READY', () => {
  expect(states.RecordFailure.Arguments.ExpressionAttributeValues[':s'].S).toContain("$prior = 'READY'");
});

test('the state machine reads only the plans and the run reports, never the landed lines', () => {
  const policies = template.findResources('AWS::IAM::Policy');
  const reads = Object.values(policies).flatMap((p) => (p as State).Properties.PolicyDocument.Statement as State[])
    .filter((s) => [s.Action].flat().includes('s3:GetObject'));
  const text = JSON.stringify(reads);
  expect(text).toContain('/_plan/*');
  expect(text).toContain('report*.json');
  expect(text).not.toMatch(/logwork\/\*"/);
});

function namedButUnused(state: State): string[] {
  const args = state.Arguments as State;
  const text = `${args.UpdateExpression} ${args.ConditionExpression}`;
  return [...Object.keys(args.ExpressionAttributeNames ?? {}), ...Object.keys(args.ExpressionAttributeValues ?? {})].filter((k) => !text.includes(k));
}

test('every DynamoDB update names only the attributes its expression uses', () => {
  const updates = Object.values(states).filter((s) => s.Resource === 'arn:aws:states:::dynamodb:updateItem');
  expect(updates.length).toBeGreaterThan(4);
  expect(updates.flatMap(namedButUnused)).toEqual([]);
});
