import { App, Stack } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { personalBucketName, personalCatalogId, personalKeyName } from '../lib/personal-grants';
import { buildStacks, testConfig } from './helpers';

const stacks = buildStacks(new App());
const templates = Object.values(stacks)
  .filter((s): s is Stack => s instanceof Stack)
  .map((s) => Template.fromStack(s));
const data = Template.fromStack(stacks.data);

function findRolesNaming(text: string): string[] {
  const names: string[] = [];
  for (const template of templates) {
    const roles = template.findResources('AWS::IAM::Role');
    const policies = template.findResources('AWS::IAM::Policy');
    for (const policy of Object.values(policies)) {
      if (!JSON.stringify(policy.Properties.PolicyDocument).includes(text)) continue;
      for (const ref of policy.Properties.Roles as { Ref: string }[]) names.push(roles[ref.Ref]?.Properties.RoleName ?? ref.Ref);
    }
  }
  return names;
}

test('the personal table bucket is KMS encrypted and has the ceap namespace', () => {
  data.hasResourceProperties('AWS::S3Tables::TableBucket', {
    TableBucketName: 'ceap-test-personal',
    EncryptionConfiguration: { SSEAlgorithm: 'aws:kms', KMSKeyArn: Match.anyValue() },
  });
  expect(personalBucketName(testConfig)).toBe('ceap-test-personal');
  expect(personalCatalogId(testConfig)).toBe('123456789012:s3tablescatalog/ceap-test-personal');
});

test('the personal key is a generated secret encrypted with the stage key', () => {
  data.hasResourceProperties('AWS::SecretsManager::Secret', {
    Name: personalKeyName(testConfig),
    KmsKeyId: Match.anyValue(),
    GenerateSecretString: { PasswordLength: 64, ExcludePunctuation: true },
  });
});

test('only the ingest role can reach the personal bucket, its catalog and the key; the executor only reads it to send', () => {
  expect(findRolesNaming('ceap-test-personal').sort()).toEqual(['ceap-test-executor-eu-west-1', 'ceap-test-glue-ingest-eu-west-1']);
  const secret = Object.keys(data.findResources('AWS::SecretsManager::Secret', { Properties: { Name: personalKeyName(testConfig) } }))[0];
  expect(findRolesNaming(secret)).toEqual(['ceap-test-glue-ingest-eu-west-1']);
  const bucket = Object.keys(data.findResources('AWS::S3Tables::TableBucket', { Properties: { TableBucketName: 'ceap-test-personal' } }))[0];
  expect(findRolesNaming(bucket)).toEqual(['ceap-test-glue-ingest-eu-west-1']);
  const key = Object.keys(data.findResources('AWS::KMS::Key', { Properties: { Description: 'ceap-test personal data key' } }))[0];
  expect(findRolesNaming(key)).toEqual(['ceap-test-glue-ingest-eu-west-1']);
});

test('the ingest job runs as the ingest role and gets the personal arguments', () => {
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-ingest',
    Role: Match.objectLike({ 'Fn::GetAtt': [Match.stringLikeRegexp('IngestRole'), 'Arn'] }),
    DefaultArguments: Match.objectLike({
      '--personal_catalog_id': '123456789012:s3tablescatalog/ceap-test-personal',
      '--personal_key_name': 'ceap/test/personal-key',
    }),
  });
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-profile',
    Role: Match.objectLike({ 'Fn::GetAtt': [Match.not(Match.stringLikeRegexp('IngestRole')), 'Arn'] }),
  });
});

test('the executor reads the personal bucket to send and never writes it or reads the key', () => {
  const control = Template.fromStack(stacks.control);
  const policies = Object.values(control.findResources('AWS::IAM::Policy')).filter((p) => JSON.stringify(p.Properties.PolicyDocument).includes('ceap-test-personal'));
  expect(policies).toHaveLength(1);
  const text = JSON.stringify(policies[0].Properties.PolicyDocument);
  expect(text).toContain('s3tables:GetTableData');
  expect(text).toContain('alias/ceap-test-personal');
  for (const write of ['s3tables:*', 'glue:CreateTable', 'glue:UpdateTable', 'personal-key']) expect(text).not.toContain(write);
  control.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-executor',
    Environment: { Variables: Match.objectLike({ CEAP_PERSONAL_CATALOG: 's3tablescatalog/ceap-test-personal' }) },
  });
});
