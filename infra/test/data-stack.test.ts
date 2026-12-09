import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { SCAN_LIMIT_BYTES } from '../lib/data-stack';
import { buildStacks, expectNagClean, newCheckedApp } from './helpers';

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
