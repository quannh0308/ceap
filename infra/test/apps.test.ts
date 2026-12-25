import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const template = Template.fromStack(buildStacks(new App()).control);

test.each([
  'GET /apps', 'GET /apps/{id}', 'POST /apps/{id}/install', 'DELETE /apps/{id}/install', 'PUT /apps/{id}/config',
  'GET /programs/{id}/apps', 'PUT /programs/{id}/apps/{appId}', 'DELETE /programs/{id}/apps/{appId}',
])('the app route %s sits behind the JWT authorizer', (key) => {
  template.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: key, AuthorizationType: 'JWT' });
});

test('the api Lambda may delete only install, connector, program-app and model items (a retire drops MODEL#<ref>/CHAMPION)', () => {
  template.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: {
      Statement: Match.arrayWith([
        Match.objectLike({
          Action: 'dynamodb:DeleteItem',
          Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['INSTALL#test', 'CONNECTOR#*', 'PROGRAM#*', 'MODEL#*'] } },
        }),
      ]),
    },
  });
  const policies = Object.values(template.findResources('AWS::IAM::Policy'));
  const deletes = policies.flatMap((p) => p.Properties.PolicyDocument.Statement)
    .filter((s: { Action: string | string[] }) => [s.Action].flat().includes('dynamodb:DeleteItem'));
  expect(deletes.every((s: { Condition?: unknown }) => s.Condition !== undefined)).toBe(true);
});
