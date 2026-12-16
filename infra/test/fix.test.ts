import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { TEST_WEBHOOK_PATH, listPublicRoutes } from '../lib/ask-resources';
import { buildStacks, testConfig } from './helpers';

const stacks = buildStacks(new App());
const data = Template.fromStack(stacks.data);
const control = Template.fromStack(stacks.control);

test('the data stack has the taxi load job with its landing file', () => {
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-taxi-load',
    DefaultArguments: Match.objectLike({ '--landing_uri': Match.anyValue(), '--datalake-formats': 'iceberg' }),
  });
});

test('the Glue role may list the taxi landing file, so the taxi load can read it', () => {
  data.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: {
      Statement: Match.arrayWith([
        Match.objectLike({
          Action: 's3:ListBucket',
          Condition: { StringLike: { 's3:prefix': Match.arrayWith(['taxi/taxi_trips.csv', 'taxi/taxi_trips.csv/*']) } },
        }),
      ]),
    },
  });
});

test('the taxi load registers the taxi_trips dataset, so a data-fix program can be created on it', () => {
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-taxi-load',
    DefaultArguments: Match.objectLike({ '--state_table': 'ceap-test-state' }),
  });
  data.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: {
      Statement: Match.arrayWith([
        Match.objectLike({
          Action: ['dynamodb:PutItem', 'dynamodb:DeleteItem', 'dynamodb:BatchWriteItem'],
          Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': Match.arrayWith(['DATASET#taxi_trips']) } },
        }),
      ]),
    },
  });
});

test('a rule on the default bus sends Glue state changes of stage jobs to the executor', () => {
  control.hasResourceProperties('AWS::Events::Rule', {
    Name: 'ceap-test-glue-job-state',
    EventBusName: Match.absent(),
    EventPattern: {
      source: ['aws.glue'],
      'detail-type': ['Glue Job State Change'],
      detail: { jobName: [{ prefix: 'ceap-test-' }] },
    },
    Targets: [
      Match.objectLike({ InputTransformer: Match.objectLike({ InputPathsMap: Match.objectLike({ 'detail-jobRunId': '$.detail.jobRunId' }) }) }),
      Match.objectLike({ InputTransformer: Match.objectLike({ InputTemplate: Match.stringLikeRegexp('glueEnded') }) }),
    ],
  });
});

test('the executor may start and read only stage Glue jobs', () => {
  const policies = control.findResources('AWS::IAM::Policy');
  const glue = Object.values(policies)
    .flatMap((p) => p.Properties.PolicyDocument.Statement as { Action: string | string[]; Resource: unknown }[])
    .filter((s) => ([] as string[]).concat(s.Action).includes('glue:StartJobRun'));
  const executor = glue.filter((s) => ([] as string[]).concat(s.Action).includes('glue:GetJob'));
  expect(executor).toHaveLength(1);
  expect(JSON.stringify(executor[0].Resource)).toContain(':job/ceap-test-*');
  expect(glue.every((s) => JSON.stringify(s.Resource).includes(':job/'))).toBe(true);
});

test('the test webhook route exists only outside prod', () => {
  control.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: 'POST /test/webhook', AuthorizationType: 'NONE' });
  const prod = listPublicRoutes({ ...testConfig, stage: 'prod' }).map(([path]) => path);
  expect(prod).not.toContain(TEST_WEBHOOK_PATH);
  expect(listPublicRoutes(testConfig).map(([path]) => path)).toContain(TEST_WEBHOOK_PATH);
});
