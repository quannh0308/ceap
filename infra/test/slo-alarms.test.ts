import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const control = Template.fromStack(buildStacks(new App()).control);

test('the stage has one alarm topic with an email subscription', () => {
  control.hasResourceProperties('AWS::SNS::Topic', { TopicName: 'ceap-test-alarms', KmsMasterKeyId: Match.anyValue() });
  control.hasResourceProperties('AWS::SNS::Subscription', { Protocol: 'email', Endpoint: 'ops@example.com', TopicArn: { Ref: Match.stringLikeRegexp('SloTopic') } });
});

test('availability under 99.9% over one hour alarms', () => {
  control.hasResourceProperties('AWS::CloudWatch::Alarm', {
    AlarmName: 'ceap-test-slo-availability', Threshold: 0.999, ComparisonOperator: 'LessThanThreshold', EvaluationPeriods: 1,
    Metrics: Match.arrayWith([Match.objectLike({ Expression: 'IF(requests > 0, 1 - errors / requests, 1)' })]),
    AlarmActions: [{ Ref: Match.stringLikeRegexp('SloTopic') }],
  });
});

test('p95 latency above 300 ms over one hour alarms', () => {
  control.hasResourceProperties('AWS::CloudWatch::Alarm', {
    AlarmName: 'ceap-test-slo-latency', Threshold: 300, ExtendedStatistic: 'p95', Period: 3600, MetricName: 'Latency',
  });
});

test('queue age over 15 minutes and any dead letter alarm', () => {
  control.hasResourceProperties('AWS::CloudWatch::Alarm', { AlarmName: 'ceap-test-slo-queue-age-0', Threshold: 900, MetricName: 'ApproximateAgeOfOldestMessage' });
  control.hasResourceProperties('AWS::CloudWatch::Alarm', {
    AlarmName: 'ceap-test-slo-dead-letters-0', Threshold: 1, MetricName: 'ApproximateNumberOfMessagesVisible', ComparisonOperator: 'GreaterThanOrEqualToThreshold',
  });
});

test('the API may list alarms, which IAM authorizes on * only, and serves GET /alarms', () => {
  const statements = [...Object.values(control.findResources('AWS::IAM::Policy')), ...Object.values(control.findResources('AWS::IAM::ManagedPolicy'))]
    .flatMap((p) => p.Properties.PolicyDocument.Statement as { Action: string | string[]; Resource: unknown }[]);
  const describe = statements.filter((s) => [s.Action].flat().includes('cloudwatch:DescribeAlarms'));
  expect(describe).toEqual([expect.objectContaining({ Action: 'cloudwatch:DescribeAlarms', Resource: '*' })]);
  control.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: 'GET /alarms', AuthorizationType: 'JWT' });
});
