import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { SCAN_LIMIT_BYTES } from '../lib/data-stack';
import { buildStacks, expectNagClean, newCheckedApp, testConfig } from './helpers';

const template = Template.fromStack(buildStacks(new App()).data);

test('creates a KMS encrypted table bucket', () => {
  template.hasResourceProperties('AWS::S3Tables::TableBucket', {
    TableBucketName: 'ceap-test-tables',
    EncryptionConfiguration: { SSEAlgorithm: 'aws:kms', KMSKeyArn: Match.anyValue() },
  });
});

test('creates the ceap namespace in the table bucket', () => {
  template.hasResourceProperties('AWS::S3Tables::Namespace', {
    Namespace: 'ceap',
    TableBucketARN: Match.anyValue(),
  });
});

test('the Athena workgroup caps each query at 1 GB scanned and encrypts results', () => {
  expect(SCAN_LIMIT_BYTES).toBe(1073741824);
  template.hasResourceProperties('AWS::Athena::WorkGroup', {
    Name: 'ceap-test',
    WorkGroupConfiguration: Match.objectLike({
      BytesScannedCutoffPerQuery: 1073741824,
      EnforceWorkGroupConfiguration: true,
      ResultConfiguration: Match.objectLike({
        EncryptionConfiguration: { EncryptionOption: 'SSE_KMS', KmsKey: Match.anyValue() },
      }),
    }),
  });
});

test('exports the table bucket and workgroup', () => {
  template.hasOutput('TableBucketArn', {});
  template.hasOutput('AthenaWorkgroup', { Value: 'ceap-test' });
});

test('passes cdk-nag AwsSolutions', () => {
  const app = newCheckedApp();
  buildStacks(app);
  expectNagClean(app);
});

test('only a stage with proofBucket gets the 7-day proof bucket and the repeat job, and nag still passes', () => {
  expect(Object.keys(template.findResources('AWS::Glue::Job', { Properties: { Name: 'ceap-test-logs-repeat' } }))).toHaveLength(0);
  const app = newCheckedApp();
  const proof = Template.fromStack(buildStacks(app, { ...testConfig, proofBucket: true }).data);
  proof.hasResourceProperties('AWS::S3::Bucket', {
    BucketName: `ceap-test-proof-${testConfig.account}`,
    LifecycleConfiguration: { Rules: Match.arrayWith([Match.objectLike({ ExpirationInDays: 7, Status: 'Enabled' })]) },
  });
  proof.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-logs-repeat',
    DefaultArguments: Match.objectLike({ '--bucket': `ceap-test-proof-${testConfig.account}` }),
  });
  expectNagClean(app);
});

test('each Firehose role gets table-level Lake Formation access to its own table, and its stream waits for the grant', () => {
  for (const table of ['actions', 'results']) {
    const grants = template.findResources('AWS::LakeFormation::PrincipalPermissions', {
      Properties: {
        Permissions: ['SELECT', 'DESCRIBE', 'INSERT', 'ALTER'],
        Resource: { Table: { CatalogId: Match.stringLikeRegexp(':s3tablescatalog/ceap-test-tables$'), DatabaseName: 'ceap', Name: table } },
      },
    });
    const [grantId] = Object.keys(grants);
    expect(grantId).toBeDefined();
    const streams = template.findResources('AWS::KinesisFirehose::DeliveryStream', {
      Properties: { DeliveryStreamName: `ceap-test-${table}` },
    });
    const [stream] = Object.values(streams);
    expect(stream.DependsOn).toContain(grantId);
  }
});

test('the Glue job role can create tables in the ceap database and read and write every table in it', () => {
  template.hasResourceProperties('AWS::LakeFormation::PrincipalPermissions', {
    Permissions: ['CREATE_TABLE', 'DESCRIBE', 'ALTER'],
    Resource: { Database: { CatalogId: Match.anyValue(), Name: 'ceap' } },
  });
  template.hasResourceProperties('AWS::LakeFormation::PrincipalPermissions', {
    Permissions: ['SELECT', 'DESCRIBE', 'INSERT', 'DELETE', 'ALTER'],
    Resource: { Table: { CatalogId: Match.anyValue(), DatabaseName: 'ceap', TableWildcard: {} } },
  });
});

test('each Firehose role can read its table bucket, which Glue checks on every federated GetTable', () => {
  for (const table of ['actions', 'results']) {
    template.hasResourceProperties('AWS::IAM::Policy', {
      Roles: [{ Ref: Match.stringLikeRegexp(`Lake${table[0].toUpperCase()}${table.slice(1)}Role`) }],
      PolicyDocument: {
        Statement: Match.arrayWith([
          Match.objectLike({ Action: ['s3tables:GetTableBucket', 's3tables:GetNamespace'], Resource: { 'Fn::GetAtt': [Match.anyValue(), 'TableBucketARN'] } }),
        ]),
      },
    });
  }
});

test('the recipe Glue role lists, writes and deletes under sagemaker/ only, for the window export and the judge step', () => {
  const statements = Object.values(template.findResources('AWS::IAM::Policy'))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as { Sid?: string; Action: string | string[]; Resource: unknown; Condition?: unknown }[]);
  const list = statements.find((st) => st.Sid === 'ListSageMakerWindows');
  const write = statements.find((st) => st.Sid === 'SageMakerWindows');
  expect(list?.Action).toBe('s3:ListBucket');
  expect(list?.Condition).toEqual({ StringLike: { 's3:prefix': ['sagemaker/*'] } });
  expect(write?.Action).toEqual(['s3:PutObject', 's3:DeleteObject']);
  expect(JSON.stringify(write?.Resource)).toContain('/sagemaker/*');
});
