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

function collectNames(template: Template): string[] {
  const resources = Object.values(template.toJSON().Resources) as { Properties?: Record<string, unknown> }[];
  const budgets = resources.map((r) => (r.Properties?.Budget ?? {}) as Record<string, unknown>);
  return [...resources.map((r) => r.Properties ?? {}), ...budgets]
    .flatMap((props) => NAME_KEYS.map((key) => props[key]))
    .filter((value): value is string => typeof value === 'string');
}

test('every named resource carries the ceap-<stage> prefix', () => {
  const stacks = buildStacks(new App());
  const names = Object.values(stacks).flatMap((stack) => collectNames(Template.fromStack(stack)));
  expect(names.length).toBeGreaterThan(10);
  for (const name of names) {
    expect(name).toMatch(/(^|\/)ceap-test(-|$)/);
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
