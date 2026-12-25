import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import jsonata from 'jsonata';
import { FAILURE_REASON } from '../lib/ingest-workflow';
import { buildStacks } from './helpers';

const stacks = buildStacks(new App());
const data = Template.fromStack(stacks.data);
const control = Template.fromStack(stacks.control);
const foundation = Template.fromStack(stacks.foundation);

interface State {
  Type: string;
  Next?: string;
  Default?: string;
  TimeoutSeconds?: string;
  Catch?: { ErrorEquals: string[]; Next: string }[];
  Arguments?: Record<string, unknown>;
  Retry?: { ErrorEquals: string[]; MaxAttempts?: number }[];
}

function readDefinition(): { States: Record<string, State>; QueryLanguage: string } {
  const machines = control.findResources('AWS::StepFunctions::StateMachine', { Properties: { StateMachineName: 'ceap-test-ingest' } });
  const parts = Object.values(machines)[0].Properties.DefinitionString['Fn::Join'][1] as unknown[];
  return JSON.parse(parts.map((p) => (typeof p === 'string' ? p : 'REF')).join(''));
}

const definition = readDefinition();

test.each([
  ['ingest', 30],
  ['profile', 30],
  ['gaps', 25],
  ['checks', 30],
  ['anomaly', 30],
])('the %s Glue job runs Glue 5.0 on 2 G.1X workers for at most %d minutes', (name, minutes) => {
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: `ceap-test-${name}`,
    GlueVersion: '5.0',
    WorkerType: 'G.1X',
    NumberOfWorkers: 2,
    Timeout: minutes,
    MaxRetries: 0,
    SecurityConfiguration: 'ceap-test-glue',
    Command: Match.objectLike({ Name: 'glueetl', PythonVersion: '3' }),
    DefaultArguments: Match.objectLike({
      '--datalake-formats': 'iceberg',
      '--catalog': 's3tablescatalog',
      '--catalog_id': '123456789012:s3tablescatalog/ceap-test-tables',
    }),
  });
});

test('the Glue security configuration encrypts logs, bookmarks and S3 with the stage key', () => {
  data.hasResourceProperties('AWS::Glue::SecurityConfiguration', {
    EncryptionConfiguration: {
      S3Encryptions: [Match.objectLike({ S3EncryptionMode: 'SSE-KMS' })],
      CloudWatchEncryption: Match.objectLike({ CloudWatchEncryptionMode: 'SSE-KMS' }),
      JobBookmarksEncryption: Match.objectLike({ JobBookmarksEncryptionMode: 'CSE-KMS' }),
    },
  });
});

function collectStatements(template: Template, roleName: string): { Action: string | string[]; Resource: unknown }[] {
  const roles = template.findResources('AWS::IAM::Role', { Properties: { RoleName: roleName } });
  const roleId = Object.keys(roles)[0];
  const policies = template.findResources('AWS::IAM::Policy');
  return Object.values(policies)
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId))
    .flatMap((p) => p.Properties.PolicyDocument.Statement);
}

test('the Glue role reads only uploads/ from the landing bucket and writes only ingest/ summaries, replay models, features, models, recipe run outputs and features app copies', () => {
  const statements = collectStatements(data, 'ceap-test-glue-eu-west-1');
  const s3Writes = statements.filter((s) => [s.Action].flat().some((a) => a.startsWith('s3:Put')));
  const landingReads = statements.filter((s) => [s.Action].flat().includes('s3:GetObject') && JSON.stringify(s.Resource).includes('landing'));
  expect(s3Writes.map((s) => JSON.stringify(s.Resource))).toEqual([
    expect.stringContaining('/ingest/*'), expect.stringContaining('/replay/*'), expect.stringMatching(/features\/\*.*models\/\*/),
    expect.stringContaining('/executions/*'), expect.stringContaining('/sagemaker/*'), expect.stringContaining('/block-in/*'),
  ]);
  expect(landingReads.map((s) => JSON.stringify(s.Resource))).toEqual([expect.stringContaining('/uploads/*')]);
  const tables = statements.find((s) => s.Action === 's3tables:*');
  expect(JSON.stringify(tables?.Resource)).toContain('/table/*');
});

test('the API role can put only under uploads/ and query only the stage workgroup', () => {
  const statements = collectStatements(control, 'ceap-test-api-eu-west-1');
  const landingPuts = statements.filter((s) => [s.Action].flat().includes('s3:PutObject') && JSON.stringify(s.Resource).includes('landingBucket'));
  expect(landingPuts).toHaveLength(1);
  expect(JSON.stringify(landingPuts[0].Resource)).toContain('/uploads/*');
  expect(landingPuts[0].Action).toEqual(['s3:PutObject', 's3:AbortMultipartUpload', 's3:ListMultipartUploadParts']);
  const athena = statements.find((s) => [s.Action].flat().includes('athena:StartQueryExecution'));
  expect(JSON.stringify(athena?.Resource)).toContain('workgroup/ceap-test');
  const dynamo = statements.find((s) => [s.Action].flat().includes('dynamodb:UpdateItem'));
  expect(dynamo?.Action).toEqual(['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:PutItem', 'dynamodb:UpdateItem']);
});

test('the landing bucket sends events to EventBridge without a custom resource', () => {
  foundation.hasResourceProperties('AWS::S3::Bucket', {
    NotificationConfiguration: { EventBridgeConfiguration: { EventBridgeEnabled: true } },
  });
  foundation.resourceCountIs('Custom::S3BucketNotifications', 0);
});

test('the upload rule starts the ingest workflow for uploads/ on the landing bucket', () => {
  control.hasResourceProperties('AWS::Events::Rule', {
    Name: 'ceap-test-upload',
    EventPattern: {
      source: ['aws.s3'],
      'detail-type': ['Object Created'],
      detail: { bucket: { name: [Match.anyValue()] }, object: { key: [{ prefix: 'uploads/' }] } },
    },
    Targets: [Match.objectLike({ Arn: Match.anyValue(), RoleArn: Match.anyValue() })],
  });
});

test('the ingest state machine is JSONata with logs and tracing', () => {
  control.hasResourceProperties('AWS::StepFunctions::StateMachine', {
    StateMachineName: 'ceap-test-ingest',
    TracingConfiguration: { Enabled: true },
    LoggingConfiguration: Match.objectLike({ Level: 'ALL' }),
  });
  expect(definition.QueryLanguage).toBe('JSONata');
});

test('the workflow keeps the flow start and the sizing estimate on the version item', () => {
  type Update = { UpdateExpression: string; ExpressionAttributeValues: Record<string, { S?: string; M?: Record<string, unknown> }> };
  const ingesting = definition.States.MarkIngesting.Arguments as Update;
  expect(ingesting.UpdateExpression).toContain('flowStartedAt = if_not_exists(flowStartedAt, :fs)');
  expect(ingesting.ExpressionAttributeValues[':fs'].S).toContain('$states.context.Execution.StartTime');
  expect(ingesting.UpdateExpression).toContain('ingestExecution = :ex');
  expect(ingesting.ExpressionAttributeValues[':ex'].S).toContain('$states.context.Execution.Id');
  const sizing = definition.States.RecordSizing.Arguments as Update;
  expect(sizing.UpdateExpression).toBe('SET expected = :e');
  expect(Object.keys(sizing.ExpressionAttributeValues[':e'].M ?? {}).sort()).toEqual(
    ['ingestMinutes', 'ingestTimeoutMinutes', 'profileMinutes', 'profileTimeoutMinutes', 'rows'],
  );
});

test('the workflow walks INGESTING, PROFILING and READY in order', () => {
  const order: string[] = [];
  for (let name: string | undefined = 'ParseUpload'; name; name = definition.States[name].Next ?? definition.States[name].Default) {
    order.push(name);
  }
  expect(order).toEqual([
    'ParseUpload',
    'ReadOwnerUnit',
    'MarkIngesting',
    'SizeInput',
    'RecordSizing',
    'CheckCeiling',
    'GateIngest',
    'RunIngest',
    'MarkProfiling',
    'GateProfile',
    'RunProfile',
    'ReadSummary',
    'KeepSnapshots',
    'MarkReady',
    'SendDatasetReady',
    'ProposeSchema',
    'GateChecks',
    'RunChecks',
    'GateAnomaly',
    'RunAnomaly',
    'PlanCube',
    'HasCubePlan',
    'CubeSkipped',
    'MineQuestions',
    'RefreshHome',
    'Ready',
  ]);
});

test('MineQuestions starts the api asynchronously and never fails the ingest', () => {
  const mine = definition.States.MineQuestions;
  expect(JSON.stringify(mine)).toContain('aws-sdk:lambda:invoke');
  expect(mine.Arguments?.InvocationType).toBe('Event');
  expect(mine.Arguments?.FunctionName).toContain('function:ceap-test-api');
  expect(mine.Catch).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], Next: 'RefreshHome' })]);
  expect(mine.Next).toBe('RefreshHome');
});

test('RefreshHome asks the api to rebuild the rollup and status columns and never fails the ingest', () => {
  const refresh = definition.States.RefreshHome;
  expect(refresh.Arguments?.InvocationType).toBe('Event');
  expect(refresh.Arguments?.Payload).toBe("{% $string({'refreshHome': $id}) %}");
  expect(refresh.Catch).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], Next: 'Ready' })]);
  expect(refresh.Next).toBe('Ready');
});

test('the rollup and status jobs write only their state items and the API may start them', () => {
  for (const name of ['rollup', 'status']) {
    data.hasResourceProperties('AWS::Glue::Job', {
      Name: `ceap-test-${name}`,
      DefaultArguments: Match.objectLike({ '--state_table': 'ceap-test-state', '--datalake-formats': 'iceberg' }),
    });
  }
  const statements = collectStatements(data, 'ceap-test-glue-eu-west-1');
  expect(JSON.stringify(statements)).toContain('"ROLLUP#*","STATUS#*"');
  const api = JSON.stringify(control.findResources('AWS::IAM::Policy'));
  expect(api).toContain('job/ceap-test-rollup');
  expect(api).toContain('job/ceap-test-status');
  control.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-api',
    Environment: { Variables: Match.objectLike({ CEAP_ROLLUP_JOB: 'ceap-test-rollup', CEAP_STATUS_JOB: 'ceap-test-status' }) },
  });
});

test('the brain job trains with xgboost, writes only brain state, and the api starts it and relearns weekly', () => {
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-brain',
    Timeout: 30,
    DefaultArguments: Match.objectLike({ '--state_table': 'ceap-test-state', '--additional-python-modules': 'xgboost==2.1.3' }),
  });
  expect(JSON.stringify(collectStatements(data, 'ceap-test-glue-eu-west-1'))).toContain('"BRAIN#*","MODEL#*@*"');
  expect(JSON.stringify(control.findResources('AWS::IAM::Policy'))).toContain('job/ceap-test-brain');
  control.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-api',
    Environment: { Variables: Match.objectLike({ CEAP_BRAIN_JOB: 'ceap-test-brain', CEAP_BRAINLEARN_STATE_MACHINE: Match.stringLikeRegexp('ceap-test-brainlearn$') }) },
  });
  control.hasResourceProperties('AWS::Events::Rule', {
    Name: 'ceap-test-brain-weekly',
    ScheduleExpression: 'cron(0 3 ? * MON *)',
    Targets: [Match.objectLike({ Input: '{"learnBrains":"weekly"}' })],
  });
  control.hasResourceProperties('AWS::Events::Rule', {
    Name: 'ceap-test-understand-hourly',
    ScheduleExpression: 'rate(1 hour)',
    Targets: [Match.objectLike({ Input: '{"understandAll":"hourly"}' })],
  });
  const briefs = ['GET /datasets/{id}/brief', 'PUT /datasets/{id}/brief', 'GET /datasets/{id}/claims', 'GET /datasets/{id}/proposals', 'POST /datasets/{id}/proposals/{goal}/decision'];
  for (const route of ['GET /datasets/{id}/brain', 'POST /datasets/{id}/brain/learn', ...briefs]) {
    control.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: route });
  }
});

test('a failed schema proposal and a failed check still end in Ready', () => {
  expect(definition.States.RecordSchemaFailure.Next).toBe('GateChecks');
  expect(definition.States.RunChecks.Catch).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], Next: 'ChecksFailed' })]);
  expect(definition.States.ChecksFailed.Next).toBe('GateAnomaly');
  expect(definition.States.RunChecks.Next).toBe('GateAnomaly');
  expect(definition.States.RunAnomaly.Catch).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], Next: 'AnomalyFailed' })]);
  expect(definition.States.AnomalyFailed.Next).toBe('PlanCube');
  expect(definition.States.RunAnomaly.Next).toBe('PlanCube');
  expect(definition.States.RunAnomaly.Arguments?.JobName).toBe('ceap-test-anomaly');
  expect(definition.States.RunChecks.Arguments?.JobName).toBe('ceap-test-checks');
});

test('the cube step plans in the API, runs gated and records why a story is not built, never failing the ingest', () => {
  const s = definition.States;
  expect(JSON.stringify(s.PlanCube.Arguments)).toContain('cubePlan');
  expect(JSON.stringify(s.HasCubePlan)).toContain('"Next":"GateCube"');
  expect(s.GateCube.Next).toBe('RunCube');
  expect(s.RunCube.Arguments?.JobName).toBe('ceap-test-cube');
  expect(JSON.stringify(s.RunCube.Arguments)).toContain('$string($cubePlan.plan)');
  expect(s.RunCube.Arguments?.ExecutionClass).toBe("{% 'FLEX' %}");
  expect(JSON.stringify(s.GateCube.Arguments)).toContain('FLEX');
  for (const name of ['PlanCube', 'GateCube', 'RunCube']) {
    expect(s[name].Catch).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], Next: 'CubeFailed' })]);
  }
  expect(s.CubeFailed.Next).toBe('MineQuestions');
  expect(s.CubeSkipped.Next).toBe('MineQuestions');
  expect(s.RunCube.Next).toBe('MineQuestions');
  expect(JSON.stringify(s.CubeFailed.Arguments)).toContain("'CUBE#' & $id");
  data.hasResourceProperties('AWS::Glue::Job', { Name: 'ceap-test-cube', Role: Match.anyValue() });
  const job = Object.values(data.findResources('AWS::Glue::Job', { Properties: { Name: 'ceap-test-cube' } }))[0] as { Properties: { Role: unknown } };
  expect(JSON.stringify(job.Properties.Role)).toContain('IngestRole');
});

test('the checks job writes only finding items and the API may start only the checks job', () => {
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-checks',
    DefaultArguments: Match.objectLike({ '--state_table': 'ceap-test-state' }),
  });
  const statements = collectStatements(data, 'ceap-test-glue-eu-west-1');
  const writes = statements.filter((s) => [s.Action].flat().some((a) => a === 'dynamodb:PutItem' || a === 'dynamodb:DeleteItem'));
  expect(writes).toEqual([
    expect.objectContaining({
      Action: ['dynamodb:PutItem', 'dynamodb:DeleteItem', 'dynamodb:BatchWriteItem'],
      Resource: 'arn:aws:dynamodb:eu-west-1:123456789012:table/ceap-test-state',
      Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['FINDING#*', 'DATASET#taxi_trips', 'FEATURES#*', 'AGREEMENT#*', 'DRIFT#*', 'ROLLUP#*', 'STATUS#*', 'BRAIN#*', 'MODEL#*@*', 'CUBE#*', 'HEALTH#*', 'HEALTHSTATE#*', 'GAPS#*', 'REMEDY#*@*'] } },
    }),
    expect.objectContaining({
      Action: 'dynamodb:PutItem',
      Resource: 'arn:aws:dynamodb:eu-west-1:123456789012:table/ceap-test-state',
      Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['AUDIT#test', 'AUDITIDX#*'] } },
    }),
  ]);
  const api = JSON.stringify(control.findResources('AWS::IAM::Policy'));
  expect(api).toContain('job/ceap-test-checks');
  control.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-api',
    Environment: { Variables: Match.objectLike({ CEAP_CHECKS_JOB: 'ceap-test-checks' }) },
  });
});

test('the anomaly job has its own read-only role that writes only finding items', () => {
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-anomaly',
    Role: Match.anyValue(),
    DefaultArguments: Match.objectLike({
      '--state_table': 'ceap-test-state',
      '--row_cap': '10000000',
      '--additional-python-modules': 'scikit-learn==1.5.2',
    }),
  });
  const statements = collectStatements(data, 'ceap-test-anomaly-eu-west-1');
  const actions = statements.flatMap((s) => [s.Action].flat());
  expect(actions.filter((a) => a.startsWith('dynamodb:')).sort()).toEqual(['dynamodb:GetItem', 'dynamodb:PutItem', 'dynamodb:Query']);
  expect(actions.filter((a) => /^(s3tables|glue|s3):.*(Delete|Create|Update|Put)/.test(a) || a === 's3tables:*')).toEqual([]);
  expect(statements).toContainEqual(
    expect.objectContaining({
      Action: 'dynamodb:PutItem',
      Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['FINDING#*'] } },
    }),
  );
  data.hasResourceProperties('AWS::LakeFormation::PrincipalPermissions', {
    Permissions: ['SELECT', 'DESCRIBE'],
    Principal: { DataLakePrincipalIdentifier: Match.objectLike({ 'Fn::GetAtt': Match.arrayWith([Match.stringLikeRegexp('AnomalyJobRole')]) }) },
  });
  expect(JSON.stringify(control.findResources('AWS::IAM::Policy'))).toContain('job/ceap-test-anomaly');
  control.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-api',
    Environment: { Variables: Match.objectLike({ CEAP_ANOMALY_JOB: 'ceap-test-anomaly' }) },
  });
});

test.each(['RunIngest', 'MarkProfiling', 'RunProfile', 'ReadSummary', 'MarkReady'])('%s catches every error into RecordFailure', (name) => {
  expect(definition.States[name].Catch).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], Next: 'RecordFailure' })]);
});

test('an upload with no pending version stops without writing', () => {
  const marking = definition.States.MarkIngesting;
  expect(marking.Arguments?.ConditionExpression).toBe('#s IN (:pending, :copying)');
  expect(marking.Catch).toEqual([{ ErrorEquals: ['DynamoDb.ConditionalCheckFailedException'], Next: 'NotPending' }]);
  expect(definition.States.NotPending.Type).toBe('Fail');
  expect(definition.States.RecordFailure.Next).toBe('IngestFailed');
});

test.each(['RunIngest', 'RunProfile', 'RunChecks', 'RunAnomaly'])('%s waits and retries when Glue has too many runs of the job', (name) => {
  expect(definition.States[name].Retry).toEqual([
    expect.objectContaining({ ErrorEquals: ['Glue.ConcurrentRunsExceededException'], MaxAttempts: 6, JitterStrategy: 'FULL' }),
  ]);
});

test('the Glue tasks take their workers and timeout from the size of the input', () => {
  const ingest = definition.States.RunIngest.Arguments as Record<string, unknown>;
  expect([ingest.NumberOfWorkers, ingest.Timeout]).toEqual(['{% $size.ingest.workers %}', '{% $size.ingestMinutes %}']);
  expect(definition.States.RunIngest.TimeoutSeconds).toBe('{% $size.ingestMinutes * 60 + 600 %}');
  expect((definition.States.RunProfile.Arguments as Record<string, unknown>).NumberOfWorkers).toBe('{% $size.profile.workers %}');
  expect((ingest.Arguments as Record<string, string>)['--manifest_uri']).toBe('{% $manifestUri %}');
  const size = definition.States.SizeInput.Arguments as { FunctionName: string; Payload: Record<string, string> };
  expect(size.Payload.op).toBe('size');
  const checks = (definition.States.RunChecks.Arguments as Record<string, string>).NumberOfWorkers;
  expect(checks).toContain('$summary.rowCount');
});

test('an estimate above the stage ceiling is refused before the gate with both numbers', async () => {
  const choice = definition.States.CheckCeiling as unknown as { Choices: { Condition: string; Next: string }[]; Default: string };
  expect(choice.Choices[0]).toEqual({ Condition: '{% $size.ingestMinutes + $size.profileMinutes > 720 %}', Next: 'RefuseCeiling' });
  expect(choice.Default).toBe('GateIngest');
  expect(definition.States.RefuseCeiling.Next).toBe('RecordFailure');
  const cause = (definition.States.RefuseCeiling as unknown as { Output: { Cause: string } }).Output.Cause;
  const text = await jsonata(cause.replace(/^\{%/, '').replace(/%\}$/, '')).evaluate({}, { size: { ingestMinutes: 700, profileMinutes: 400 } });
  expect(text).toBe('the ingest and profile may take 19 hours with their timeouts, above the stage ceiling ingest.maxHours of 12 hours');
});

const glueCause = JSON.stringify({ JobRunState: 'FAILED', ErrorMessage: 'IngestError: the file has no data rows' });

test.each([
  [{ Error: 'States.TaskFailed', Cause: glueCause }, 'IngestError: the file has no data rows'],
  [{ Error: 'States.Timeout' }, 'States.Timeout'],
  [{ Error: 'S3.NoSuchKey', Cause: 'The key does not exist' }, 'S3.NoSuchKey: The key does not exist'],
])('the failure reason reads the Glue error message', async (input, want) => {
  const expression = FAILURE_REASON.replace(/^\{%/, '').replace(/%\}$/, '');
  const parse = (text: string) => JSON.parse(text);
  const got = await jsonata(expression).evaluate({}, { states: { input }, parse });
  expect(got).toBe(want);
});

test('the gaps Glue job reads the state table and sends to the stage bus', () => {
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-gaps',
    DefaultArguments: Match.objectLike({ '--state_table': 'ceap-test-state', '--bus_name': 'ceap-test' }),
  });
  const statements = collectStatements(data, 'ceap-test-glue-eu-west-1');
  const read = statements.find((s) => [s.Action].flat().includes('dynamodb:GetItem'));
  expect(read?.Resource).toBe('arn:aws:dynamodb:eu-west-1:123456789012:table/ceap-test-state');
  const send = statements.find((s) => s.Action === 'events:PutEvents');
  expect(send?.Resource).toBe('arn:aws:events:eu-west-1:123456789012:event-bus/ceap-test');
});

test('every job that reads a program spec installs PyYAML, which Glue 5.0 does not ship', () => {
  for (const name of ['gaps', 'outcomes', 'replay', 'features']) {
    data.hasResourceProperties('AWS::Glue::Job', {
      Name: `ceap-test-${name}`,
      DefaultArguments: Match.objectLike({ '--additional-python-modules': 'pyyaml==6.0.4' }),
    });
  }
  for (const name of ['train', 'score']) {
    data.hasResourceProperties('AWS::Glue::Job', {
      Name: `ceap-test-${name}`,
      DefaultArguments: Match.objectLike({ '--additional-python-modules': 'pyyaml==6.0.4,xgboost==2.1.3' }),
    });
  }
});

test('a check that does not run writes why on the version item', () => {
  expect(definition.States.RunChecks.Catch).toEqual([expect.objectContaining({ Next: 'ChecksFailed' })]);
  expect(definition.States.ChecksFailed.Type).toBe('Task');
  expect(JSON.stringify(definition.States.ChecksFailed.Arguments)).toContain('SET checksSkipped = :r');
  expect(JSON.stringify(definition.States.AnomalyFailed.Arguments)).toContain('the anomaly check did not run');
});

test('the lists job runs as the ingest role, reads run snapshots and updates only target list items', () => {
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-recipe-lists',
    DefaultArguments: Match.objectLike({ '--state_table': 'ceap-test-state', '--personal_catalog_id': Match.anyValue() }),
  });
  const job = Object.values(data.findResources('AWS::Glue::Job', { Properties: { Name: 'ceap-test-recipe-lists' } }))[0] as { Properties: { Role: unknown } };
  expect(JSON.stringify(job.Properties.Role)).toContain('IngestRole');
  const targets = collectStatements(data, 'ceap-test-glue-ingest-eu-west-1').filter((s) => JSON.stringify(s).includes('TARGETS#'));
  expect(targets).toEqual([expect.objectContaining({ Action: 'dynamodb:UpdateItem', Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['TARGETS#*'] } } })]);
});
