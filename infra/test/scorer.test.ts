import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const template = Template.fromStack(buildStacks(new App()).control);

test('the scorer Lambda is arm64 with 512 MB and the hold timer settings', () => {
  template.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-scorer',
    Architectures: ['arm64'],
    MemorySize: 512,
    Environment: { Variables: Match.objectLike({ CEAP_HOLD_GROUP: Match.anyValue(), CEAP_EXECUTOR_ARN: Match.anyValue() }) },
  });
  template.hasResourceProperties('AWS::Scheduler::ScheduleGroup', { Name: 'ceap-test-holds' });
});

test('the check route goes to the scorer with the Cognito authorizer', () => {
  template.hasResourceProperties('AWS::ApiGatewayV2::Route', {
    RouteKey: 'POST /programs/{id}/check',
    AuthorizationType: 'JWT',
    Target: Match.anyValue(),
  });
});

test('the online score route goes to the scorer with the Cognito authorizer', () => {
  template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: 'POST /programs/{id}/score', AuthorizationType: 'JWT' });
});

test('the scorer reads only the models prefix of the artifacts bucket', () => {
  const policies = template.findResources('AWS::IAM::Policy', { Properties: { Roles: [{ Ref: Match.stringLikeRegexp('ScorerRole') }] } });
  const text = JSON.stringify(policies);
  expect(text).toContain('/models/*');
  expect(text).not.toContain('s3:PutObject');
  expect(text).toContain('scheduler:CreateSchedule');
  expect(text).toContain('lambda:InvokeFunction');
});

test('the scorer may query gsi1, so its guard reads the unit tree', () => {
  const policies = template.findResources('AWS::IAM::Policy', { Properties: { Roles: [{ Ref: Match.stringLikeRegexp('ScorerRole') }] } });
  expect(JSON.stringify(policies)).toMatch(/dynamodb:Query.*\/index\/gsi1/);
});
