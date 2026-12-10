import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks, expectNagClean, newCheckedApp } from './helpers';

const template = Template.fromStack(buildStacks(new App()).control);

function findMcpPolicyActions(): string[] {
  const policies = template.findResources('AWS::IAM::Policy', {
    Properties: { Roles: [{ Ref: Match.stringLikeRegexp('McpRole') }] },
  });
  const statements = Object.values(policies).flatMap((p) => p.Properties.PolicyDocument.Statement);
  return statements.flatMap((s: { Action: string | string[] }) => (Array.isArray(s.Action) ? s.Action : [s.Action]));
}

test('the mcp Lambda is arm64 with 512 MB and a 25 second timeout', () => {
  template.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-mcp',
    Architectures: ['arm64'],
    MemorySize: 512,
    Timeout: 25,
    Runtime: 'provided.al2023',
    Environment: { Variables: Match.objectLike({ CEAP_STAGE: 'test', CEAP_VERSION: 'abc1234' }) },
  });
});

test('ANY /mcp sits behind the JWT authorizer', () => {
  template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: 'ANY /mcp', AuthorizationType: 'JWT' });
  template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: 'GET /runs/{runId}/actions/{actionId}', AuthorizationType: 'JWT' });
});

test('/mcp is throttled at 10 requests per second with a burst of 20', () => {
  template.hasResourceProperties('AWS::ApiGatewayV2::Stage', {
    RouteSettings: { 'ANY /mcp': { ThrottlingRateLimit: 10, ThrottlingBurstLimit: 20 } },
  });
});

test('the mcp role reads, starts runs and uses approval tokens but cannot send, delete or read secrets', () => {
  const actions = findMcpPolicyActions();
  expect(actions).toEqual(expect.arrayContaining(['dynamodb:GetItem', 'athena:StartQueryExecution', 'bedrock:InvokeModel', 'states:StartExecution']));
  const forbidden = actions.filter((a) => /^(ses|sns|secretsmanager|firehose|cognito-idp):/.test(a) || a === 'dynamodb:DeleteItem');
  expect(forbidden).toEqual([]);
});

test('the mcp role updates only the control table, for run approvals and token uses', () => {
  const policies = template.findResources('AWS::IAM::Policy', { Properties: { Roles: [{ Ref: Match.stringLikeRegexp('McpRole') }] } });
  const statements = Object.values(policies).flatMap((p) => p.Properties.PolicyDocument.Statement as { Action: string[]; Resource: unknown }[]);
  const updates = statements.filter((st) => [st.Action].flat().includes('dynamodb:UpdateItem'));
  expect(updates.map((st) => st.Resource)).toEqual([{ 'Fn::GetAtt': [expect.stringMatching(/^State/), 'Arn'] }]);
});

test('the control stack with the mcp face passes cdk-nag', () => {
  const app = newCheckedApp();
  buildStacks(app);
  expectNagClean(app);
});
