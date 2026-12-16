import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { AUDIT_RETENTION_DAYS } from '../lib/audit-archive';
import { buildStacks } from './helpers';

let template: Template;

beforeAll(() => {
  template = Template.fromStack(buildStacks(new App()).control);
});

test('the audit bucket locks each copy for 400 days in governance mode', () => {
  template.hasResourceProperties('AWS::S3::Bucket', {
    BucketName: Match.stringLikeRegexp('^ceap-test-audit-'),
    ObjectLockEnabled: true,
    ObjectLockConfiguration: { ObjectLockEnabled: 'Enabled', Rule: { DefaultRetention: { Mode: 'GOVERNANCE', Days: AUDIT_RETENTION_DAYS } } },
    VersioningConfiguration: { Status: 'Enabled' },
  });
});

test('the state table streams new images to the API function for audit items only', () => {
  template.hasResourceProperties('AWS::DynamoDB::GlobalTable', { StreamSpecification: { StreamViewType: 'NEW_IMAGE' } });
  template.hasResourceProperties('AWS::Lambda::EventSourceMapping', {
    FilterCriteria: { Filters: [{ Pattern: Match.stringLikeRegexp('AUDIT#') }] },
    DestinationConfig: { OnFailure: Match.anyValue() },
  });
});

test('the API role may not update or delete an audit item', () => {
  const roles = { ...template.findResources('AWS::IAM::Policy'), ...template.findResources('AWS::IAM::ManagedPolicy') };
  const deny = Object.values(roles).flatMap((r) => r.Properties.PolicyDocument.Statement as { Effect: string; Action: string[]; Condition?: unknown }[])
    .find((st) => st.Effect === 'Deny' && JSON.stringify(st.Condition ?? {}).includes('AUDIT#'));
  expect(deny?.Action).toEqual(['dynamodb:UpdateItem', 'dynamodb:DeleteItem']);
});

test('the audit routes are read and append only', () => {
  const routes = Object.values(template.findResources('AWS::ApiGatewayV2::Route')).map((r) => r.Properties.RouteKey as string);
  expect(routes).toEqual(expect.arrayContaining(['GET /audit', 'GET /models', 'POST /memos', 'PUT /memos/{id}', 'PUT /reports/{id}', 'DELETE /reports/{id}']));
  expect(routes.filter((r) => r.includes('/audit'))).toEqual(['GET /audit']);
});
