import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const control = Template.fromStack(buildStacks(new App()).control);
const modelArn = 'arn:aws:bedrock:eu-west-1::foundation-model/anthropic.claude-3-haiku-20240307-v1:0';

function collectApiStatements(): { Action: string | string[]; Resource: unknown }[] {
  const roles = control.findResources('AWS::IAM::Role', { Properties: { RoleName: 'ceap-test-api-eu-west-1' } });
  const roleId = Object.keys(roles)[0];
  return Object.values(control.findResources('AWS::IAM::Policy'))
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

test('the API may put and query items on the state table only', () => {
  const dynamo = statements.filter(hasPrefix('dynamodb:'));
  expect(dynamo).toHaveLength(1);
  expect(dynamo[0].Action).toEqual(expect.arrayContaining(['dynamodb:PutItem', 'dynamodb:Query']));
  expect(JSON.stringify(dynamo[0].Resource)).toContain('State');
  expect(JSON.stringify(dynamo[0].Resource)).not.toContain('*');
});

test('the API may invoke exactly one Bedrock model', () => {
  const bedrock = statements.filter(hasPrefix('bedrock:'));
  expect(bedrock).toEqual([expect.objectContaining({ Action: 'bedrock:InvokeModel', Resource: modelArn })]);
});
