import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const stacks = buildStacks(new App());
const control = Template.fromStack(stacks.control);

test('a receipts file dropped under handoff/ invokes the api Lambda with its key', () => {
  control.hasResourceProperties('AWS::Events::Rule', {
    Name: 'ceap-test-receipts',
    EventPattern: {
      source: ['aws.s3'],
      'detail-type': ['Object Created'],
      detail: Match.objectLike({ object: { key: [{ wildcard: 'handoff/*.receipts.jsonl' }] } }),
    },
    Targets: [Match.objectLike({
      InputTransformer: Match.objectLike({ InputTemplate: Match.stringLikeRegexp('"receiptsFile"') }),
      RetryPolicy: { MaximumRetryAttempts: 2 },
    })],
  });
});

test('the api Lambda reads only receipts files from the artifacts bucket', () => {
  const statements = [...Object.values(control.findResources('AWS::IAM::Policy')), ...Object.values(control.findResources('AWS::IAM::ManagedPolicy'))]
    .flatMap((p) => p.Properties.PolicyDocument.Statement)
    .filter((s) => JSON.stringify(s.Resource).includes('receipts.jsonl'));
  expect(statements).toHaveLength(1);
  expect(statements[0].Action).toBe('s3:GetObject');
});

test('the artifacts bucket sends object events to EventBridge', () => {
  Template.fromStack(stacks.foundation).hasResourceProperties('AWS::S3::Bucket', {
    BucketName: Match.stringLikeRegexp('artifacts'),
    NotificationConfiguration: { EventBridgeConfiguration: { EventBridgeEnabled: true } },
  });
});
