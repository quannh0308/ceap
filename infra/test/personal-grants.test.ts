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
      const allows = (policy.Properties.PolicyDocument.Statement as { Effect: string }[]).filter((s) => s.Effect === 'Allow');
      if (!JSON.stringify(allows).includes(text)) continue;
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

test('only the ingest role can reach the personal bucket, its catalog and the key; the block runner writes person target lists, and the executor, the read role and the probe only read it', () => {
  expect(findRolesNaming('ceap-test-personal').sort()).toEqual([
    'ceap-test-blockrun',
    'ceap-test-executor-eu-west-1',
    'ceap-test-glue-ingest-eu-west-1',
    'ceap-test-glue-probe-eu-west-1',
    'ceap-test-personal-read',
  ]);
  const secret = Object.keys(data.findResources('AWS::SecretsManager::Secret', { Properties: { Name: personalKeyName(testConfig) } }))[0];
  expect(findRolesNaming(secret)).toEqual(['ceap-test-glue-ingest-eu-west-1']);
  const bucket = Object.keys(data.findResources('AWS::S3Tables::TableBucket', { Properties: { TableBucketName: 'ceap-test-personal' } }))[0];
  expect(findRolesNaming(bucket)).toEqual(['ceap-test-glue-ingest-eu-west-1']);
  const key = Object.keys(data.findResources('AWS::KMS::Key', { Properties: { Description: 'ceap-test personal hash key' } }))[0];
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

test('the executor has no personal table right of its own; it assumes the read role per dataset', () => {
  const control = Template.fromStack(stacks.control);
  const policies = Object.values(control.findResources('AWS::IAM::Policy')).filter((p) => JSON.stringify(p.Properties.Roles).includes('ExecutorRole'));
  const statements = policies.flatMap((p) => p.Properties.PolicyDocument.Statement as { Action: string | string[]; Resource: unknown }[]);
  const text = JSON.stringify(statements);
  expect(text).not.toContain('bucket/ceap-test-personal');
  expect(text).not.toContain('s3tablescatalog/ceap-test-personal');
  expect(text).not.toContain('personal-key');
  expect(statements).toContainEqual(
    expect.objectContaining({ Action: ['sts:AssumeRole', 'sts:TagSession'], Resource: 'arn:aws:iam::123456789012:role/ceap-test-personal-read' }),
  );
  control.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-executor',
    Environment: {
      Variables: Match.objectLike({
        CEAP_PERSONAL_CATALOG: 's3tablescatalog/ceap-test-personal',
        CEAP_PERSONAL_READ_ROLE: 'arn:aws:iam::123456789012:role/ceap-test-personal-read',
        CEAP_PERSONAL_WORKGROUP: 'ceap-test-personal',
      }),
    },
  });
});

test('the read role trusts only named roles, only with the tag dataset, and reads only ds_<tag>', () => {
  const control = Template.fromStack(stacks.control);
  const readRole = Object.values(control.findResources('AWS::IAM::Role', { Properties: { RoleName: 'ceap-test-personal-read' } }))[0];
  expect(readRole.Properties.MaxSessionDuration).toBe(3600);
  const trust = readRole.Properties.AssumeRolePolicyDocument.Statement as { Action: string[]; Principal: { AWS: unknown }; Condition: unknown }[];
  expect(trust.map((st) => JSON.stringify(st.Principal.AWS))).toEqual([
    expect.stringMatching(/ExecutorRole/),
    JSON.stringify('arn:aws:iam::123456789012:role/ceap-test-glue-probe-eu-west-1'),
  ]);
  for (const st of trust) {
    expect(st.Action).toEqual(['sts:AssumeRole', 'sts:TagSession']);
    expect(st.Condition).toEqual({ Null: { 'aws:RequestTag/dataset': 'false' }, 'ForAllValues:StringEquals': { 'aws:TagKeys': ['dataset'] } });
  }
  const role = Object.keys(control.findResources('AWS::IAM::Role', { Properties: { RoleName: 'ceap-test-personal-read' } }))[0];
  const policy = Object.values(control.findResources('AWS::IAM::Policy')).find((p) => JSON.stringify(p.Properties.Roles).includes(role))!;
  const statements = policy.Properties.PolicyDocument.Statement as { Action: string | string[]; Condition?: Record<string, Record<string, string>> }[];
  const tableReads = statements.filter((st) => [st.Action].flat().some((a) => ['s3tables:GetTable', 's3tables:GetTableData', 's3tables:GetTableMetadataLocation'].includes(a)));
  expect(tableReads).toHaveLength(1);
  const tag = 'ds_${aws:PrincipalTag/dataset}';
  expect(tableReads[0].Condition).toEqual({
    StringEquals: { 's3tables:namespace': 'ceap', 's3tables:tableName': [tag, `${tag}__profiles`, `${tag}__find_segments`, `${tag}__find_anomalies`] },
  });
  expect(JSON.stringify(statements)).not.toMatch(/s3tables:\*|s3tables:Put|Create|Delete|secretsmanager/);
  const results = statements.find((st) => [st.Action].flat().includes('s3:PutObject')) as unknown as { Resource: unknown };
  expect(JSON.stringify(results.Resource)).toContain('/athena-personal/${aws:PrincipalTag/dataset}/*');
  control.hasResourceProperties('AWS::IAM::Policy', {
    Roles: [{ Ref: role }],
    PolicyDocument: Match.objectLike({
      Statement: Match.arrayWith([Match.objectLike({ Action: ['athena:StartQueryExecution', 'athena:GetQueryExecution', 'athena:GetQueryResults'], Resource: 'arn:aws:athena:eu-west-1:123456789012:workgroup/ceap-test-personal' })]),
    }),
  });
});

test('the probe job holds no s3tables right on the personal bucket and assumes the read role', () => {
  const probe = Object.values(data.findResources('AWS::IAM::Policy')).filter((p) => JSON.stringify(p.Properties.Roles).includes('ProbeRole'));
  const text = JSON.stringify(probe.map((p) => p.Properties.PolicyDocument));
  expect(text).toContain('arn:aws:iam::123456789012:role/ceap-test-personal-read');
  expect(text).toContain('secret:ceap/test/personal-run/*');
  expect(text).not.toContain('personal-key');
  const statements = probe.flatMap((p) => p.Properties.PolicyDocument.Statement as { Action: string | string[]; Resource: unknown }[]);
  const personalTables = statements.filter((st) => [st.Action].flat().some((a) => a.startsWith('s3tables:')) && JSON.stringify(st.Resource).includes('ceap-test-personal'));
  expect(personalTables).toEqual([]);
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-personal-probe',
    GlueVersion: '5.0',
    DefaultArguments: Match.objectLike({ '--read_role_arn': 'arn:aws:iam::123456789012:role/ceap-test-personal-read', '--run_secret_prefix': 'ceap/test/personal-run/' }),
  });
});

test('the personal workgroup lets each query pick its result place and encrypts results', () => {
  data.hasResourceProperties('AWS::Athena::WorkGroup', {
    Name: 'ceap-test-personal',
    WorkGroupConfiguration: Match.objectLike({
      EnforceWorkGroupConfiguration: false,
      BytesScannedCutoffPerQuery: Match.anyValue(),
      ResultConfiguration: { EncryptionConfiguration: { EncryptionOption: 'SSE_KMS', KmsKey: Match.anyValue() } },
    }),
  });
});
