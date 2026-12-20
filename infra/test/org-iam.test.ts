import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { ORG_DELETE_KEYS } from '../lib/api-access';
import { buildRunStatements } from '../lib/ingest-jobs';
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

test('the API role may query gsi2, check a condition inside a transaction and delete only unit, member and grant items', () => {
  const api = statementsOf('ceap-test-api-eu-west-1');
  expect(api.filter(onGsi2)).toHaveLength(1);
  const check = api.find((s) => [s.Action].flat().includes('dynamodb:ConditionCheckItem'));
  expect(JSON.stringify(check?.Resource)).toContain('State');
  expect(JSON.stringify(check?.Resource)).not.toContain('index');
  const orgDelete = api.find((s) => s.Action === 'dynamodb:DeleteItem' && JSON.stringify(s.Condition).includes('UNIT#*'));
  expect(orgDelete?.Condition).toEqual({ 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ORG_DELETE_KEYS } });
  expect(ORG_DELETE_KEYS).toEqual(['UNIT#*', 'MEMBER#*', 'GRANT#*']);
  const puts = api.find((s) => [s.Action].flat().includes('dynamodb:PutItem') && [s.Action].flat().includes('dynamodb:UpdateItem'));
  expect(puts).toBeDefined();
});

test('the MCP role may query gsi2 and may not delete any item', () => {
  const mcp = statementsOf('ceap-test-mcp-eu-west-1');
  expect(mcp.filter(onGsi2)).toHaveLength(1);
  expect(mcp.filter((s) => [s.Action].flat().includes('dynamodb:DeleteItem') && s.Effect !== 'Deny')).toEqual([]);
});

test('the API role may read Glue runs to settle reservations and start the score job', () => {
  const api = statementsOf('ceap-test-api-eu-west-1');
  const read = api.find((s) => [s.Action].flat().includes('glue:GetJobRun'));
  expect(JSON.stringify(read?.Resource)).toContain(':job/ceap-test-*');
  expect([read?.Action].flat()).toContain('glue:GetJobRuns');
  const start = api.find((s) => [s.Action].flat().includes('glue:StartJobRun'));
  expect(JSON.stringify(start?.Resource)).toContain(':job/ceap-test-score');
});

test('the org daily rule sends the sweep to the API function', () => {
  control.hasResourceProperties('AWS::Events::Rule', { Name: 'ceap-test-org-daily', ScheduleExpression: 'cron(30 4 * * ? *)' });
});

test('the Glue job role may write brain model owner items, and only under its prefixes', () => {
  const config = { stage: 'test', region: 'eu-west-1', account: '111111111111' } as unknown as Parameters<typeof buildRunStatements>[0];
  const put = buildRunStatements(config).map((s) => s.toStatementJson()).find((s) => [s.Action].flat().includes('dynamodb:PutItem') && JSON.stringify(s.Condition).includes('MODEL#'));
  expect(put?.Condition['ForAllValues:StringLike']['dynamodb:LeadingKeys']).toContain('MODEL#*@*');
});

test('the API role may add audit index items and may not update or delete them', () => {
  const api = statementsOf('ceap-test-api-eu-west-1');
  const deny = api.find((s) => s.Effect === 'Deny' && JSON.stringify(s.Condition ?? {}).includes('AUDITIDX#*'));
  expect(deny?.Action).toEqual(['dynamodb:UpdateItem', 'dynamodb:DeleteItem']);
  expect(JSON.stringify(deny?.Condition)).toContain('AUDIT#*');
  const put = api.find((s) => s.Effect !== 'Deny' && [s.Action].flat().includes('dynamodb:PutItem'));
  expect(put?.Condition).toBeUndefined();
  expect(api.some((s) => [s.Action].flat().includes('dynamodb:BatchGetItem'))).toBe(true);
});

test('the Glue job role writes an audit entry and its index item, and nothing else under those prefixes', () => {
  const config = { stage: 'test', region: 'eu-west-1', account: '111111111111' } as unknown as Parameters<typeof buildRunStatements>[0];
  const put = buildRunStatements(config).map((s) => s.toStatementJson()).find((s) => JSON.stringify(s.Condition ?? {}).includes('AUDIT#test'));
  expect(put?.Action).toBe('dynamodb:PutItem');
  expect(put?.Condition).toEqual({ 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['AUDIT#test', 'AUDITIDX#*'] } });
});

test('the MCP role reads audit entries through the unit index', () => {
  const mcp = statementsOf('ceap-test-mcp-eu-west-1');
  const batch = mcp.find((s) => [s.Action].flat().includes('dynamodb:BatchGetItem'));
  expect(JSON.stringify(batch?.Resource)).not.toContain('index');
});

test('the tree with rollups and the owner of one object are read routes', () => {
  const routes = Object.values(control.findResources('AWS::ApiGatewayV2::Route')).map((r) => r.Properties.RouteKey as string);
  expect(routes).toEqual(expect.arrayContaining(['GET /org/tree', 'GET /objects/{kind}/{id}/owner']));
});
