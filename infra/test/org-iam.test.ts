import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { ORG_DELETE_KEYS } from '../lib/api-access';
import { buildStacks } from './helpers';

type Statement = { Effect?: string; Action: string | string[]; Resource: unknown; Condition?: unknown };

const control = Template.fromStack(buildStacks(new App()).control);

function statementsOf(roleName: string): Statement[] {
  const roles = control.findResources('AWS::IAM::Role', { Properties: { RoleName: roleName } });
  const roleId = Object.keys(roles)[0];
  expect(roleId).toBeDefined();
  return [...Object.values(control.findResources('AWS::IAM::Policy')), ...Object.values(control.findResources('AWS::IAM::ManagedPolicy'))]
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
}

const onGsi2 = (s: Statement) => [s.Action].flat().includes('dynamodb:Query') && JSON.stringify(s.Resource).includes('/index/gsi2');

test('the API role may query gsi2, check a condition inside a transaction and delete only unit and member items', () => {
  const api = statementsOf('ceap-test-api-eu-west-1');
  expect(api.filter(onGsi2)).toHaveLength(1);
  const check = api.find((s) => s.Action === 'dynamodb:ConditionCheckItem');
  expect(JSON.stringify(check?.Resource)).toContain('State');
  expect(JSON.stringify(check?.Resource)).not.toContain('index');
  const orgDelete = api.find((s) => s.Action === 'dynamodb:DeleteItem' && JSON.stringify(s.Condition).includes('UNIT#*'));
  expect(orgDelete?.Condition).toEqual({ 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ORG_DELETE_KEYS } });
  expect(ORG_DELETE_KEYS).toEqual(['UNIT#*', 'MEMBER#*']);
  const puts = api.find((s) => [s.Action].flat().includes('dynamodb:PutItem') && [s.Action].flat().includes('dynamodb:UpdateItem'));
  expect(puts).toBeDefined();
});

test('the MCP role may query gsi2 and may not delete any item', () => {
  const mcp = statementsOf('ceap-test-mcp-eu-west-1');
  expect(mcp.filter(onGsi2)).toHaveLength(1);
  expect(mcp.filter((s) => [s.Action].flat().includes('dynamodb:DeleteItem') && s.Effect !== 'Deny')).toEqual([]);
});
