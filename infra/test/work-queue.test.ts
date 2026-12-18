import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { listLambdaApps, synthAppTemplate } from '../lib/app-stack';
import { buildStacks } from './helpers';

const template = Template.fromStack(buildStacks(new App()).control);

type Statement = { Action: string | string[]; Resource: unknown; Condition?: unknown };

function findPolicy(roleName: RegExp): Statement[] {
  const roles = template.findResources('AWS::IAM::Role', { Properties: { RoleName: Match.stringLikeRegexp(roleName.source) } });
  const [roleId] = Object.keys(roles);
  const policies = [...Object.values(template.findResources('AWS::IAM::Policy')), ...Object.values(template.findResources('AWS::IAM::ManagedPolicy'))];
  return policies
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId))
    .flatMap((p) => p.Properties.PolicyDocument.Statement);
}

test('the work queue redrives three times into a 14-day dead-letter queue', () => {
  template.hasResourceProperties('AWS::SQS::Queue', {
    QueueName: 'ceap-test-work', VisibilityTimeout: 900,
    RedrivePolicy: { maxReceiveCount: 3, deadLetterTargetArn: Match.anyValue() },
    KmsMasterKeyId: Match.anyValue(),
  });
  template.hasResourceProperties('AWS::SQS::Queue', { QueueName: 'ceap-test-work-dlq', MessageRetentionPeriod: 1209600 });
});

test('the worker reads one message at a time with two at most in flight', () => {
  template.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-worker', Timeout: 720,
    Environment: { Variables: Match.objectLike({ CEAP_TABLE_NAME: Match.anyValue(), CEAP_LANDING_BUCKET: Match.anyValue() }) },
  });
  template.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-worker-dlq', Environment: { Variables: Match.objectLike({ CEAP_WORKER_MODE: 'dead_letter' }) },
  });
  expect(Object.values(template.findResources('AWS::Lambda::EventSourceMapping')).filter((m) => !JSON.stringify(m).includes('StreamArn'))).toHaveLength(3);
  template.hasResourceProperties('AWS::Lambda::EventSourceMapping', { BatchSize: 1, FunctionResponseTypes: ['ReportBatchItemFailures'], ScalingConfig: { MaximumConcurrency: 2 } });
});

test('a message in the dead-letter queue raises an alarm on an SNS topic', () => {
  template.hasResourceProperties('AWS::CloudWatch::Alarm', {
    AlarmName: 'ceap-test-work-gave-up', MetricName: 'NumberOfMessagesSent', Threshold: 1, AlarmActions: [Match.anyValue()],
  });
  template.hasResourceProperties('AWS::SNS::Subscription', { Protocol: 'email' });
});

test('the worker role touches only connector and dataset items, uploads and app functions', () => {
  const statements = findPolicy(/^ceap-test-worker-/);
  const items = statements.find((s) => [s.Action].flat().includes('dynamodb:UpdateItem'));
  expect(items?.Condition).toEqual({ 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['CONNECTOR#*', 'DATASET#*'] } });
  const put = statements.find((s) => s.Action === 's3:PutObject');
  expect(JSON.stringify(put?.Resource)).toMatch(/uploads\/\*/);
  const invoke = statements.find((s) => s.Action === 'lambda:InvokeFunction');
  expect(JSON.stringify(invoke?.Resource)).toMatch(/function:ceap-test-app-\*/);
  expect(statements.some((s) => JSON.stringify(s.Action).includes('*'))).toBe(false);
});

test('the api Lambda may send to the work queue and knows its url', () => {
  template.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-api', Environment: { Variables: Match.objectLike({ CEAP_WORK_QUEUE_URL: Match.anyValue() }) },
  });
  expect(findPolicy(/^ceap-test-api-/).some((s) => s.Action === 'sqs:SendMessage')).toBe(true);
});

test('only connector apps get the ten-minute timeout', () => {
  const apps = listLambdaApps();
  const timeouts = Object.fromEntries(apps.map((a) => {
    const fn = Object.values((synthAppTemplate('test', a) as { Resources: Record<string, { Type: string; Properties: { Timeout?: number } }> }).Resources)
      .find((r) => r.Type === 'AWS::Lambda::Function');
    return [a.id, fn?.Properties.Timeout];
  }));
  expect(timeouts).toEqual({ 'csv-url-connector': 600, 'github-route': 25, 'log-connector': 600, 'rag-enrich': 600, 'slack-ask': 25 });
});

test('the worker can read the lake to build an app index, the dead-letter worker cannot', () => {
  template.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-worker', Environment: { Variables: Match.objectLike({ CEAP_ATHENA_WORKGROUP: Match.anyValue(), CEAP_TABLE_CATALOG: Match.anyValue() }) },
  });
  const worker = findPolicy(/^ceap-test-worker-eu/);
  expect(worker.some((s) => [s.Action].flat().includes('athena:StartQueryExecution'))).toBe(true);
  const dlq = findPolicy(/^ceap-test-worker-dlq-/);
  expect(dlq.some((s) => [s.Action].flat().includes('athena:StartQueryExecution'))).toBe(false);
});

test('the arbiter may call app methods with their signing keys', () => {
  const arbiter = findPolicy(/^ceap-test-arbiter-/);
  const invoke = arbiter.find((s) => s.Action === 'lambda:InvokeFunction');
  expect(JSON.stringify(invoke?.Resource)).toMatch(/function:ceap-test-app-\*/);
  expect(arbiter.some((s) => JSON.stringify(s.Resource).includes('signing-key-*'))).toBe(true);
});
