import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import jsonata from 'jsonata';
import { SCHEMA_FAILURE_REASON } from '../lib/ingest-workflow';
import { buildStacks } from './helpers';

const control = Template.fromStack(buildStacks(new App()).control);
const modelArn = 'arn:aws:bedrock:eu-west-1::foundation-model/anthropic.claude-3-haiku-20240307-v1:0';

interface State {
  Type: string;
  Next?: string;
  Catch?: { ErrorEquals: string[]; Next: string }[];
  Arguments?: Record<string, unknown>;
}

function readStates(): Record<string, State> {
  const machines = control.findResources('AWS::StepFunctions::StateMachine', { Properties: { StateMachineName: 'ceap-test-ingest' } });
  const parts = Object.values(machines)[0].Properties.DefinitionString['Fn::Join'][1] as unknown[];
  return JSON.parse(parts.map((p) => (typeof p === 'string' ? p : 'REF')).join('')).States;
}

const states = readStates();

function collectStatements(roleName: string): { Action: string | string[]; Resource: unknown }[] {
  const roles = control.findResources('AWS::IAM::Role', { Properties: { RoleName: roleName } });
  const roleId = Object.keys(roles)[0];
  return Object.values(control.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId))
    .flatMap((p) => p.Properties.PolicyDocument.Statement);
}

test('the proposer Lambda is arm64, 256 MB, 120 seconds, with the model id', () => {
  control.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-proposer',
    Runtime: 'provided.al2023',
    Architectures: ['arm64'],
    MemorySize: 256,
    Timeout: 120,
    Environment: {
      Variables: {
        CEAP_STAGE: 'test',
        CEAP_TABLE_NAME: Match.anyValue(),
        CEAP_ATHENA_WORKGROUP: Match.anyValue(),
        CEAP_TABLE_CATALOG: 's3tablescatalog/ceap-test-tables',
        CEAP_BEDROCK_MODEL_ID: 'anthropic.claude-3-haiku-20240307-v1:0',
      },
    },
  });
});

test('the proposer may invoke one Bedrock model and write only proposed checks and needs', () => {
  const statements = collectStatements('ceap-test-proposer-eu-west-1');
  const bedrock = statements.filter((s) => [s.Action].flat().some((a) => a.startsWith('bedrock:')));
  expect(bedrock).toEqual([expect.objectContaining({ Action: 'bedrock:InvokeModel', Resource: modelArn })]);
  const dynamo = statements.find((s) => [s.Action].flat().some((a) => a.startsWith('dynamodb:')));
  expect(dynamo?.Action).toEqual(['dynamodb:GetItem', 'dynamodb:UpdateItem']);
  const athena = statements.find((s) => [s.Action].flat().includes('athena:StartQueryExecution'));
  expect(JSON.stringify(athena?.Resource)).toContain('workgroup/ceap-test');
  const actions = statements.flatMap((s) => [s.Action].flat());
  expect(actions).not.toContain('s3:DeleteObject');
  const put = statements.find((s) => [s.Action].flat().includes('dynamodb:PutItem'));
  expect((put as { Condition?: unknown } | undefined)?.Condition).toEqual({ 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['CHECK#*', 'NEED#*'] } });
});

test('ProposeSchema runs after MarkReady and the DatasetReady event, and catches into RecordSchemaFailure', () => {
  expect(states.MarkReady.Next).toBe('SendDatasetReady');
  expect(states.SendDatasetReady.Next).toBe('ProposeSchema');
  expect(states.ProposeSchema.Next).toBe('GateChecks');
  expect(states.ProposeSchema.Catch).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], Next: 'RecordSchemaFailure' })]);
  expect(states.ProposeSchema.Arguments?.Payload).toEqual({ datasetId: '{% $id %}', version: '{% $version %}' });
  expect(states.RecordSchemaFailure.Next).toBe('GateChecks');
});

test('RecordSchemaFailure writes NEEDS_INPUT only on a READY version', () => {
  const args = states.RecordSchemaFailure.Arguments as Record<string, unknown>;
  expect(args.ConditionExpression).toBe('#s = :ready');
  expect(args.UpdateExpression).toBe('SET schemaStatus = :ss, #schema = :sc');
  expect(JSON.stringify(args.ExpressionAttributeValues)).toContain('NEEDS_INPUT');
});

test('the schema failure reason names the error type', async () => {
  const expression = SCHEMA_FAILURE_REASON.replace(/^\{%/, '').replace(/%\}$/, '');
  const got = await jsonata(expression).evaluate({}, { states: { input: { Error: 'Lambda.Unknown', Cause: 'x' } } });
  expect(got).toBe('the schema proposal failed: Lambda.Unknown');
});

test('the proposer may read table metadata, which Glue checks on every federated GetTable of an S3 table', () => {
  const statements = collectStatements('ceap-test-proposer-eu-west-1');
  const tables = statements.find((s) => [s.Action].flat().includes('s3tables:GetTableData'));
  expect([tables?.Action].flat()).toContain('s3tables:GetTable');
});
