import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const NAME_KEYS = [
  'AliasName',
  'BucketName',
  'TableBucketName',
  'UserPoolName',
  'ClientName',
  'BudgetName',
  'Name',
  'TableName',
  'FunctionName',
  'RoleName',
  'LogGroupName',
  'AuthorizerName',
];

const STAGE_SCOPED_TYPES = ['AWS::S3Tables::Table'];

function collectNames(template: Template): string[] {
  const all = Object.values(template.toJSON().Resources) as { Type: string; Properties?: Record<string, unknown> }[];
  const resources = all.filter((r) => !STAGE_SCOPED_TYPES.includes(r.Type));
  const budgets = resources.map((r) => (r.Properties?.Budget ?? {}) as Record<string, unknown>);
  return [...resources.map((r) => r.Properties ?? {}), ...budgets]
    .flatMap((props) => NAME_KEYS.map((key) => props[key]))
    .filter((value): value is string => typeof value === 'string');
}

test('every named resource carries the ceap-<stage> prefix, or ceap/<stage>/ for a secret', () => {
  const stacks = buildStacks(new App());
  const names = Object.values(stacks).flatMap((stack) => collectNames(Template.fromStack(stack)));
  expect(names.length).toBeGreaterThan(10);
  for (const name of names) {
    expect(name).toMatch(/(^|\/)ceap-test(-|$)|^ceap\/test\//);
  }
});

test('every bucket blocks public access and denies requests without TLS', () => {
  const template = Template.fromStack(buildStacks(new App()).foundation);
  const buckets = template.findResources('AWS::S3::Bucket');
  const policies = Object.values(template.findResources('AWS::S3::BucketPolicy'));
  expect(policies).toHaveLength(Object.keys(buckets).length);
  for (const bucket of Object.values(buckets)) {
    expect(bucket.Properties.PublicAccessBlockConfiguration.BlockPublicPolicy).toBe(true);
  }
  for (const policy of policies) {
    const statements = policy.Properties.PolicyDocument.Statement as { Condition?: unknown }[];
    expect(statements.some((s) => JSON.stringify(s.Condition) === '{"Bool":{"aws:SecureTransport":"false"}}')).toBe(true);
  }
});

test('the Iceberg tables sit in the stage table bucket', () => {
  const template = Template.fromStack(buildStacks(new App()).data);
  const tables = Object.values(template.findResources('AWS::S3Tables::Table'));
  expect(tables.map((t) => t.Properties.TableName).sort()).toEqual(['actions', 'gaps', 'outcomes', 'results']);
  for (const table of tables) {
    expect(JSON.stringify(table.Properties.TableBucketARN)).toContain('TableBucket');
  }
});
