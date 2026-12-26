import { readFileSync } from 'node:fs';
import { join } from 'node:path';

import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks, expectNagClean, newCheckedApp } from './helpers';

const template = Template.fromStack(buildStacks(new App()).control);

test('the state table is on demand, KMS encrypted, with pk and sk', () => {
  template.hasResourceProperties('AWS::DynamoDB::GlobalTable', {
    TableName: 'ceap-test-state',
    BillingMode: 'PAY_PER_REQUEST',
    KeySchema: [
      { AttributeName: 'pk', KeyType: 'HASH' },
      { AttributeName: 'sk', KeyType: 'RANGE' },
    ],
    SSESpecification: { SSEEnabled: true, SSEType: 'KMS' },
    Replicas: [
      Match.objectLike({
        PointInTimeRecoverySpecification: { PointInTimeRecoveryEnabled: true },
        SSESpecification: { KMSMasterKeyId: Match.anyValue() },
      }),
    ],
  });
});

test('the state table has gsi1 to find a run by id', () => {
  template.hasResourceProperties('AWS::DynamoDB::GlobalTable', {
    GlobalSecondaryIndexes: [
      {
        IndexName: 'gsi1',
        KeySchema: [
          { AttributeName: 'gsi1pk', KeyType: 'HASH' },
          { AttributeName: 'gsi1sk', KeyType: 'RANGE' },
        ],
        Projection: { ProjectionType: 'ALL' },
      },
      Match.objectLike({ IndexName: 'gsi2' }),
    ],
  });
});

test('creates the event bus', () => {
  template.hasResourceProperties('AWS::Events::EventBus', { Name: 'ceap-test' });
});

test('the API Lambda is arm64 on provided.al2023 with its config', () => {
  template.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-api',
    Runtime: 'provided.al2023',
    Architectures: ['arm64'],
    Handler: 'bootstrap',
    MemorySize: 1769,
    Timeout: 90,
    Environment: {
      Variables: {
        CEAP_STAGE: 'test',
        CEAP_TABLE_NAME: Match.anyValue(),
        CEAP_BUS_NAME: Match.anyValue(),
        CEAP_VERSION: 'abc1234',
        CEAP_LANDING_BUCKET: Match.anyValue(),
        CEAP_ATHENA_WORKGROUP: Match.anyValue(),
        CEAP_TABLE_CATALOG: 's3tablescatalog/ceap-test-tables',
        CEAP_BEDROCK_MODEL_ID: 'anthropic.claude-3-haiku-20240307-v1:0',
        CEAP_RUN_STATE_MACHINE: Match.anyValue(),
        CEAP_USER_POOL_ID: Match.anyValue(),
        CEAP_KEY_ID: Match.anyValue(),
        CEAP_ANSWER_KEY_SECRET: 'ceap/test/answer-token-key',
        CEAP_RESULTS_STREAM: Match.anyValue(),
      },
    },
  });
});

test('every log group keeps logs for 30 days', () => {
  const groups = template.findResources('AWS::Logs::LogGroup');
  expect(Object.keys(groups)).toHaveLength(28);
  for (const group of Object.values(groups)) {
    expect(group.Properties.RetentionInDays).toBe(30);
  }
});

test('GET /health sits behind the Cognito JWT authorizer', () => {
  template.hasResourceProperties('AWS::ApiGatewayV2::Authorizer', {
    AuthorizerType: 'JWT',
    IdentitySource: ['$request.header.Authorization'],
    JwtConfiguration: { Audience: [Match.anyValue(), Match.anyValue()], Issuer: Match.anyValue() },
  });
  template.hasResourceProperties('AWS::ApiGatewayV2::Route', {
    RouteKey: 'GET /health',
    AuthorizationType: 'JWT',
    AuthorizerId: Match.anyValue(),
  });
});

test('every dataset route sits behind the JWT authorizer', () => {
  for (const key of ['POST /datasets', 'GET /datasets/{id}', 'GET /datasets/{id}/profile', 'PATCH /datasets/{id}/schema',
    'GET /datasets/{id}/insights', 'POST /datasets/{id}/insights/run',
    'GET /datasets/{id}/checks', 'PUT /datasets/{id}/checks/{checkId}', 'POST /datasets/{id}/findings/{checkId}/expected']) {
    template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: key, AuthorizationType: 'JWT' });
  }
});

test('the data home routes sit behind the JWT authorizer', () => {
  for (const key of ['GET /datasets/{id}/home', 'GET /datasets/{id}/products', 'GET /datasets/{id}/customers', 'GET /datasets/{id}/actions',
    'POST /datasets/{id}/actions/{actionId}/start', 'GET /datasets/{id}/status', 'PUT /datasets/{id}/status']) {
    template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: key, AuthorizationType: 'JWT' });
  }
});

test('the workbench routes sit behind the JWT authorizer', () => {
  for (const key of ['GET /families/{id}/pipeline', 'GET /pins/{id}', 'POST /pins/{id}/rerun', 'GET /lineage', 'GET /search', 'GET /about/capabilities']) {
    template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: key, AuthorizationType: 'JWT' });
  }
});

test('the ingest workflow turns off snapshot expiry on each dataset table before it marks the version READY', () => {
  const machines = template.findResources('AWS::StepFunctions::StateMachine');
  const ingest = Object.values(machines).find((m) => JSON.stringify(m.Properties.StateMachineName).includes('-ingest'));
  const definition = JSON.stringify(ingest?.Properties.DefinitionString);
  expect(definition).toContain('aws-sdk:s3tables:putTableMaintenanceConfiguration');
  expect(definition).toContain('icebergSnapshotManagement');
  expect(definition).toMatch(/KeepSnapshots.{0,400}MarkReady/);
  expect(definition).not.toMatch(/Status[^,]{0,8}enabled/);
});

test('the run routes sit behind the JWT authorizer', () => {
  for (const key of ['POST /programs/{id}/preview', 'POST /programs/{id}/runs', 'GET /runs/{id}', 'POST /runs/{id}/approve']) {
    template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: key, AuthorizationType: 'JWT' });
  }
});

function readOperations(): string[] {
  let path = '';
  const out: string[] = [];
  for (const line of readFileSync(join(__dirname, '../../api/openapi.yaml'), 'utf8').split('\n')) {
    const found = /^ {2}(\/\S*):\s*$/.exec(line);
    if (found) path = found[1];
    const method = /^ {4}(get|put|post|delete|patch):/.exec(line);
    if (method && path !== '/mcp') out.push(`${method[1].toUpperCase()} ${path}`);
  }
  return out;
}

test('every operation in the REST contract has an API Gateway route', () => {
  const keys = Object.values(template.findResources('AWS::ApiGatewayV2::Route')).map((r) => r.Properties.RouteKey);
  const missing = readOperations().filter((op) => !keys.includes(op));
  expect(readOperations().length).toBeGreaterThan(40);
  expect(missing).toEqual([]);
});

test('PUT /programs/{id}/actions sits behind the JWT authorizer', () => {
  template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: 'PUT /programs/{id}/actions', AuthorizationType: 'JWT' });
});

function readApiActions(): string[] {
  const policies = template.findResources('AWS::IAM::Policy', { Properties: { Roles: [{ Ref: Match.stringLikeRegexp('^ApiRole') }] } });
  const statements = Object.values(policies).flatMap((p) => p.Properties.PolicyDocument.Statement);
  return statements.flatMap((s: { Action: string | string[] }) => [s.Action].flat());
}

test('the API role may store program secrets, read the pool and run the channel test calls', () => {
  const actions = readApiActions();
  for (const action of ['secretsmanager:CreateSecret', 'secretsmanager:PutSecretValue', 'cognito-idp:AdminGetUser', 'ses:GetEmailIdentity', 'sns:GetTopicAttributes']) {
    expect(actions).toContain(action);
  }
  expect(actions).not.toContain('ses:SendEmail');
  template.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: {
      Statement: Match.arrayWith([
        Match.objectLike({
          Action: ['secretsmanager:CreateSecret', 'secretsmanager:PutSecretValue', 'secretsmanager:GetSecretValue'],
          Resource: [
            'arn:aws:secretsmanager:eu-west-1:123456789012:secret:ceap/test/program/*',
            'arn:aws:secretsmanager:eu-west-1:123456789012:secret:ceap/test/dataset/*',
          ],
        }),
      ]),
    },
  });
});

test('the API role writes data request files only under handoff/needs/', () => {
  const policies = Object.values(template.findResources('AWS::IAM::Policy'));
  const statements = policies.flatMap((p) => p.Properties.PolicyDocument.Statement);
  const puts = statements.filter((s: { Action: string | string[] }) => s.Action === 's3:PutObject');
  expect(JSON.stringify(puts)).toContain('/handoff/needs/*');
  template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: 'PUT /datasets/{id}/owner' });
});

test('the API role runs uploads in parts on uploads/ only, and the stage key covers the landing bucket', () => {
  const statements = Object.values(template.findResources('AWS::IAM::Policy')).flatMap((p) => p.Properties.PolicyDocument.Statement);
  const parts = statements.filter((s: { Action: string | string[]; Resource: unknown }) =>
    Array.isArray(s.Action) && s.Action.includes('s3:ListMultipartUploadParts') && JSON.stringify(s.Resource).includes('/uploads/*'));
  expect(parts).toHaveLength(1);
  expect(parts[0].Action).toEqual(['s3:PutObject', 's3:AbortMultipartUpload', 's3:ListMultipartUploadParts']);
  const keys = statements.filter((s: { Action: string | string[] }) => Array.isArray(s.Action) && s.Action.includes('kms:GenerateDataKey') && s.Action.includes('kms:Decrypt'));
  expect(keys.length).toBeGreaterThan(0);
  for (const route of ['GET /datasets/{id}/upload', 'DELETE /datasets/{id}/upload', 'POST /datasets/{id}/upload/parts', 'POST /datasets/{id}/upload/complete']) {
    template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: route });
  }
});

test('a non-prod stage has the upload proof client, with no AWS right but its logs and traces', () => {
  template.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'ceap-test-upload-proof', MemorySize: 2048, Timeout: 900 });
  const role = Object.entries(template.findResources('AWS::IAM::Policy')).filter(([id]) => id.startsWith('UploadProofRole'));
  expect(role).toHaveLength(1);
  const actions = role[0][1].Properties.PolicyDocument.Statement.flatMap((s: { Action: string | string[] }) => [s.Action].flat());
  expect(actions.sort()).toEqual(['logs:CreateLogStream', 'logs:PutLogEvents', 'xray:PutTelemetryRecords', 'xray:PutTraceSegments']);
});

test('GET /answer, POST /results and the non-prod test webhook skip the JWT', () => {
  for (const key of ['GET /answer', 'POST /results']) {
    template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: key, AuthorizationType: 'NONE' });
  }
  const routes = Object.values(template.findResources('AWS::ApiGatewayV2::Route'));
  const open = routes.filter((r) => r.Properties.AuthorizationType === 'NONE').map((r) => r.Properties.RouteKey);
  expect(open.sort()).toEqual(['GET /answer', 'POST /results', 'POST /test/webhook']);
});

test('the answer token key is a KMS encrypted secret and the asks have an SES configuration set', () => {
  template.hasResourceProperties('AWS::SecretsManager::Secret', {
    Name: 'ceap/test/answer-token-key',
    KmsKeyId: Match.anyValue(),
    GenerateSecretString: Match.objectLike({ PasswordLength: 64 }),
  });
  template.hasResourceProperties('AWS::SES::ConfigurationSet', { Name: 'ceap-test-asks' });
});

test('the default stage writes access logs', () => {
  template.hasResourceProperties('AWS::ApiGatewayV2::Stage', {
    StageName: '$default',
    AutoDeploy: true,
    AccessLogSettings: Match.objectLike({ DestinationArn: Match.anyValue() }),
  });
});

test('creates no VPC, NAT gateway or VPC endpoint', () => {
  for (const type of ['AWS::EC2::VPC', 'AWS::EC2::NatGateway', 'AWS::EC2::VPCEndpoint']) {
    template.resourceCountIs(type, 0);
  }
});

test('exports the outputs the CLI reads', () => {
  for (const key of ['ApiUrl', 'StateTableName', 'BusName']) {
    template.hasOutput(key, {});
  }
});

test('passes cdk-nag AwsSolutions', () => {
  const app = newCheckedApp();
  buildStacks(app);
  expectNagClean(app);
});

test('GET /programs/{id}/readout sits behind the JWT authorizer and the API reads the replay model', () => {
  template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: 'GET /programs/{id}/readout', AuthorizationType: 'JWT' });
  template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: 'GET /programs/{id}/candidates', AuthorizationType: 'JWT' });
  template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: 'GET /programs/{id}/candidate', AuthorizationType: 'JWT' });
  template.hasResourceProperties('AWS::Lambda::Function', {
    Environment: { Variables: Match.objectLike({ CEAP_ARTIFACTS_BUCKET: Match.anyValue(), CEAP_ATHENA_WORKGROUP: Match.anyValue() }) },
  });
  const statements = Object.values(template.findResources('AWS::IAM::Policy'))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as { Action: string | string[]; Resource: unknown }[])
    .filter((s) => s.Action === 's3:GetObject' && JSON.stringify(s.Resource).includes('/replay/*'));
  expect(statements.length).toBeGreaterThan(0);
});

test('every control Lambda role can read every lake table through Lake Formation', () => {
  const grants = template.findResources('AWS::LakeFormation::PrincipalPermissions', {
    Properties: { Permissions: ['SELECT', 'DESCRIBE'], Resource: { Table: Match.objectLike({ DatabaseName: 'ceap', TableWildcard: {} }) } },
  });
  expect(Object.keys(grants)).toHaveLength(7);
});

test('the API Lambda carries one API Gateway permission for all routes, so its policy stays under the size limit', () => {
  const permissions = Object.values(template.findResources('AWS::Lambda::Permission', { Properties: { Principal: 'apigateway.amazonaws.com' } }));
  const api = permissions.filter((p) => JSON.stringify(p.Properties.SourceArn).includes('/*/*"'));
  expect(api.length).toBeGreaterThanOrEqual(1);
  expect(permissions.length).toBeLessThan(10);
});

test('the API may list the tables of both table buckets and the landing prefixes for the brief, and nothing more', () => {
  const docs = [
    ...Object.values(template.findResources('AWS::IAM::Policy')).map((p) => p.Properties.PolicyDocument),
    ...Object.values(template.findResources('AWS::IAM::ManagedPolicy')).map((p) => p.Properties.PolicyDocument),
    ...Object.values(template.findResources('AWS::IAM::Role')).flatMap((r) => (r.Properties.Policies ?? []).map((p: { PolicyDocument: unknown }) => p.PolicyDocument)),
  ];
  const statements = docs.flatMap((d) => d.Statement as { Action: string | string[]; Resource: unknown }[]);
  const list = statements.filter((s) => ([] as string[]).concat(s.Action).includes('s3tables:ListTables'));
  expect(list.length).toBeGreaterThan(0);
  expect(list.every((s) => ([] as string[]).concat(s.Action).every((a) => a === 's3tables:ListTables'))).toBe(true);
  expect(JSON.stringify(list.map((s) => s.Resource))).toContain('ceap-test-personal');
  const fn = Object.values(template.findResources('AWS::Lambda::Function')).find((f) => f.Properties.FunctionName === 'ceap-test-api');
  expect(fn?.Properties.Environment.Variables.CEAP_PERSONAL_TABLE_BUCKET_ARN).toContain(':bucket/ceap-test-personal');
});

test('the monthly cost check reads Cost Explorer and writes only the COST# month keys', () => {
  template.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'ceap-test-cost-check', Architectures: ['arm64'] });
  template.hasResourceProperties('AWS::Events::Rule', { Name: 'ceap-test-cost-check-monthly', ScheduleExpression: 'cron(0 6 2 * ? *)' });
  template.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: {
      Statement: Match.arrayWith([
        Match.objectLike({ Action: ['ce:GetCostAndUsage', 'ce:ListCostAllocationTags'], Resource: '*' }),
        Match.objectLike({
          Action: ['dynamodb:Query', 'dynamodb:PutItem'],
          Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['COST#_all', 'COST#_stage'] } },
        }),
      ]),
    },
  });
});

test('a recipe flow that ends tells the API function to build the stored Models list again', () => {
  template.hasResourceProperties('AWS::Events::Rule', {
    Name: 'ceap-test-model-list-changed',
    EventPattern: Match.objectLike({ source: ['aws.states'], detail: Match.objectLike({ status: ['SUCCEEDED', 'FAILED', 'TIMED_OUT', 'ABORTED'] }) }),
    Targets: [Match.objectLike({ Input: '{"modelsChanged":"a recipe flow ended"}' })],
  });
});
