import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const control = Template.fromStack(buildStacks(new App()).control);
const modelArn = 'arn:aws:bedrock:eu-west-1::foundation-model/anthropic.claude-3-haiku-20240307-v1:0';

function collectApiStatements(): { Action: string | string[]; Resource: unknown }[] {
  const roles = control.findResources('AWS::IAM::Role', { Properties: { RoleName: 'ceap-test-api-eu-west-1' } });
  const roleId = Object.keys(roles)[0];
  return [...Object.values(control.findResources('AWS::IAM::Policy')), ...Object.values(control.findResources('AWS::IAM::ManagedPolicy'))]
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId))
    .flatMap((p) => p.Properties.PolicyDocument.Statement);
}

const statements = collectApiStatements();
const hasPrefix = (prefix: string) => (s: { Action: string | string[] }) => [s.Action].flat().some((a) => a.startsWith(prefix));

test('every program route sits behind the JWT authorizer', () => {
  for (const key of ['POST /programs', 'POST /programs/draft', 'GET /programs/{id}']) {
    control.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: key, AuthorizationType: 'JWT' });
  }
});

test('the API may put and query items on the state table, query gsi1 and gsi2 and delete only installs, units and members', () => {
  const all = statements.filter(hasPrefix('dynamodb:'));
  const dynamo = all.filter((s) => (s as { Effect?: string }).Effect !== 'Deny' && !JSON.stringify(s.Resource).includes('Stream'));
  expect(all.filter((s) => (s as { Effect?: string }).Effect === 'Deny')).toEqual([expect.objectContaining({ Action: ['dynamodb:UpdateItem', 'dynamodb:DeleteItem'] })]);
  expect(dynamo).toHaveLength(6);
  const deletes = dynamo.filter((s) => s.Action === 'dynamodb:DeleteItem').map((s) => JSON.stringify((s as { Condition?: unknown }).Condition));
  expect(deletes).toEqual([expect.stringContaining('UNIT#*'), expect.stringContaining('INSTALL#test')]);
  const queries = dynamo.filter((s) => s.Action === 'dynamodb:Query').map((s) => JSON.stringify(s.Resource));
  expect(queries).toEqual([expect.stringContaining('/index/gsi1'), expect.stringContaining('/index/gsi2')]);
  expect(dynamo[0].Action).toEqual(expect.arrayContaining(['dynamodb:PutItem', 'dynamodb:Query']));
  expect(JSON.stringify(dynamo[0].Resource)).toContain('State');
  expect(JSON.stringify(dynamo[0].Resource)).not.toContain('*');
});

test('the API may invoke the stage model, the embedding model and the brief model only, besides the free ask grants', () => {
  const freeAsk = (s: { Action: string | string[]; Resource: unknown }) => /KnowledgeBase|claude-haiku-4-5|claude-sonnet-4-6/.test(JSON.stringify(s));
  const bedrock = statements.filter(hasPrefix('bedrock:')).filter((s) => !freeAsk(s));
  expect(bedrock).toEqual([expect.objectContaining({ Action: 'bedrock:InvokeModel', Resource: [modelArn, expect.stringContaining('foundation-model/amazon.titan-embed-text-v2:0'), expect.stringContaining('foundation-model/amazon.nova-pro-v1:0')] })]);
});

test('the API may start only the run, train, brain learn, outcome score, recipe, checks, import and install state machines and send only to the stage bus', () => {
  const start = statements.filter(hasPrefix('states:')).filter((st) => JSON.stringify(st.Action).includes('StartExecution')).sort((a, b) => Number(JSON.stringify(a.Resource).includes('InstallStateMachine')) - Number(JSON.stringify(b.Resource).includes('InstallStateMachine')));
  expect(start).toEqual([
    expect.objectContaining({ Action: 'states:StartExecution' }),
    expect.objectContaining({ Action: ['states:StartExecution', 'states:ListExecutions'], Resource: expect.stringContaining('stateMachine:ceap-test-train') }),
    expect.objectContaining({ Action: 'states:StartExecution' }),
    expect.objectContaining({ Action: 'states:StartExecution' }),
    expect.objectContaining({ Action: 'states:StartExecution' }),
    expect.objectContaining({ Action: 'states:StartExecution' }),
  ]);
  expect(JSON.stringify(start[2].Resource)).toMatch(/ceap-test-brainlearn.*ceap-test-outcomescore/);
  expect(JSON.stringify(start[3].Resource)).toMatch(/ceap-test-recipe-train.*ceap-test-recipe-score.*ceap-test-recipe-experiment/);
  expect(JSON.stringify(start[4].Resource)).toMatch(/ceap-test-checks.*ceap-test-import/);
  expect(JSON.stringify(start[5].Resource)).toContain('InstallStateMachine');
  expect(JSON.stringify(start[0].Resource)).toContain('RunStateMachine');
  const send = statements.filter(hasPrefix('events:'));
  expect(send).toEqual([expect.objectContaining({ Action: 'events:PutEvents' }), expect.objectContaining({ Action: 'events:DescribeRule' })]);
  const reads = statements.filter(hasPrefix('states:')).filter((st) => !JSON.stringify(st.Action).includes('StartExecution'));
  expect(reads.flatMap((st) => st.Action)).toEqual(['states:DescribeStateMachine', 'states:ListExecutions', 'states:DescribeExecution', 'states:GetExecutionHistory']);
});
