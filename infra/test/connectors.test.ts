import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const template = Template.fromStack(buildStacks(new App()).control);

function findApiPolicy(): { Action: string | string[]; Resource: unknown; Condition?: unknown }[] {
  const roles = template.findResources('AWS::IAM::Role', { Properties: { RoleName: Match.stringLikeRegexp('^ceap-test-api-') } });
  const [roleId] = Object.keys(roles);
  const policies = [...Object.values(template.findResources('AWS::IAM::Policy')), ...Object.values(template.findResources('AWS::IAM::ManagedPolicy'))]
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId));
  return policies.flatMap((p) => p.Properties.PolicyDocument.Statement);
}

test.each(['PUT /apps/{id}/connectors/{datasetId}', 'DELETE /apps/{id}/connectors/{datasetId}', 'POST /apps/{id}/connectors/{datasetId}/runs', 'GET /connector-runs/{id}'])(
  'the connector route %s sits behind the JWT authorizer', (key) => {
    template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: key, AuthorizationType: 'JWT' });
  });

test('the connector schedule role may only send to the work queue', () => {
  template.hasResourceProperties('AWS::IAM::Role', {
    RoleName: Match.stringLikeRegexp('^ceap-test-connector-scheduler-'),
    AssumeRolePolicyDocument: {
      Statement: [Match.objectLike({ Principal: { Service: 'scheduler.amazonaws.com' }, Condition: { StringEquals: { 'aws:SourceAccount': Match.anyValue() } } })],
    },
  });
  const roles = template.findResources('AWS::IAM::Role', { Properties: { RoleName: Match.stringLikeRegexp('^ceap-test-connector-scheduler-') } });
  const [roleId] = Object.keys(roles);
  const statements = Object.values(template.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId))
    .flatMap((p) => p.Properties.PolicyDocument.Statement);
  expect(statements.map((s) => s.Action)).toEqual(['sqs:SendMessage', ['kms:Decrypt', 'kms:GenerateDataKey']]);
  expect(JSON.stringify(statements[0].Resource)).toMatch(/WorkQueue/);
});

test('the api Lambda manages only the app connector schedules and passes the role only to Scheduler', () => {
  const statements = findApiPolicy();
  const schedule = statements.find((s) => [s.Action].flat().includes('scheduler:CreateSchedule'));
  expect([schedule?.Action].flat().sort()).toEqual(['scheduler:CreateSchedule', 'scheduler:DeleteSchedule', 'scheduler:UpdateSchedule']);
  expect(JSON.stringify(schedule?.Resource)).toMatch(/schedule\/default\/ceap-test-app-\*/);
  const pass = statements.find((s) => s.Action === 'iam:PassRole' && JSON.stringify(s.Resource).includes('ConnectorScheduler'));
  expect(pass?.Condition).toEqual({ StringEquals: { 'iam:PassedToService': 'scheduler.amazonaws.com' } });
  const invoke = statements.find((s) => s.Action === 'lambda:InvokeFunction' && JSON.stringify(s.Resource).includes('-app-'));
  expect(JSON.stringify(invoke?.Resource)).toMatch(/function:ceap-test-app-\*/);
});

test('the api Lambda knows the schedule target and role', () => {
  template.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-api',
    Environment: { Variables: Match.objectLike({ CEAP_CONNECTOR_TARGET_ARN: Match.anyValue(), CEAP_CONNECTOR_ROLE_ARN: Match.anyValue() }) },
  });
});
