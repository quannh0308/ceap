import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const stacks = buildStacks(new App());
const control = Template.fromStack(stacks.control);
const data = Template.fromStack(stacks.data);
const foundation = Template.fromStack(stacks.foundation);

interface State {
  Type: string;
  Next?: string;
  End?: boolean;
  Catch?: { ErrorEquals: string[]; Next: string }[];
  Retry?: { ErrorEquals: string[]; MaxAttempts?: number }[];
  Arguments?: Record<string, unknown>;
  ItemBatcher?: { MaxItemsPerBatch: number };
  ItemReader?: { Arguments: { Key: string } };
  MaxConcurrency?: number;
  ItemProcessor?: { States: Record<string, State> };
}

function readDefinition(name: string): { States: Record<string, State>; StartAt: string } {
  const machines = control.findResources('AWS::StepFunctions::StateMachine', { Properties: { StateMachineName: name } });
  const body = Object.values(machines)[0].Properties.DefinitionString;
  const parts = (typeof body === 'string' ? [body] : body['Fn::Join'][1]) as unknown[];
  return JSON.parse(parts.map((p) => (typeof p === 'string' ? p : 'REF')).join(''));
}

const imports = readDefinition('ceap-test-import');
const ingest = readDefinition('ceap-test-ingest');

test('the import lists and estimates, or copies, completes and starts the ingest', () => {
  expect(imports.States.PickMode.Type).toBe('Choice');
  expect(imports.States.ListSource.Next).toBe('RecordEstimate');
  expect(imports.States.RecordEstimate.Next).toBe('MarkEstimated');
  expect(imports.States.MarkEstimated.Next).toBe('Estimated');
  expect(imports.States.MarkCopying.Next).toBe('ReadOwnerUnit');
  expect(imports.States.GateCopy.Next).toBe('Copy');
  expect(imports.States.Copy.Next).toBe('Complete');
  expect(imports.States.Complete.Next).toBe('SettleCopy');
  expect(imports.States.SettleCopy.Next).toBe('PickVerify');
  expect(imports.States.StartIngest.End).toBe(true);
  expect(JSON.stringify(imports.States.StartIngest.Arguments)).toContain("'import'");
});

test('the copy map runs batches of 20 at the stage concurrency from the items file', () => {
  const copy = imports.States.Copy as Required<State>;
  expect(copy.ItemBatcher.MaxItemsPerBatch).toBe(20);
  expect(copy.MaxConcurrency).toBe(8);
  expect(copy.ItemReader.Arguments.Key).toContain("/_plan/' & 'items.json'");
  expect((imports.States.Complete as Required<State>).ItemReader.Arguments.Key).toContain('completes.json');
});

test('a copy child never retries a changed source and the complete map has its own child', () => {
  const retry = (imports.States.Copy as Required<State>).ItemProcessor.States.CopyBatch.Retry as State['Retry'] & object;
  expect(retry[0]).toEqual({ ErrorEquals: ['SourceChanged'], MaxAttempts: 0 });
  expect(retry[1]).toEqual(expect.objectContaining({ ErrorEquals: ['States.ALL'], MaxAttempts: 3 }));
  expect(Object.keys((imports.States.Complete as Required<State>).ItemProcessor.States)).toEqual(['CompleteUpload']);
});

test.each(['Copy', 'Complete', 'StartIngest'])('a failed %s aborts the open uploads and marks the version failed', (name) => {
  expect(imports.States[name].Catch?.[0].Next).toBe('AbortUploads');
  expect(imports.States.AbortUploads.Next).toBe('RecordFailure');
  expect(JSON.stringify(imports.States.RecordFailure.Arguments)).toContain('FAILED');
});

test('a second start of the same copy fails without marking the version failed', () => {
  expect(imports.States.MarkCopying.Catch?.[0]).toEqual(expect.objectContaining({ ErrorEquals: ['DynamoDb.ConditionalCheckFailedException'], Next: 'NotEstimated' }));
});

test('the ingest takes an import hand-off and an import version in COPYING', () => {
  expect(ingest.StartAt).toBe('PickInput');
  expect(ingest.States.ParseImport.Next).toBe('ReadOwnerUnit');
  expect(ingest.States.ParseUpload.Next).toBe('ReadOwnerUnit');
  expect(JSON.stringify(ingest.States.MarkIngesting.Arguments)).toContain('#s IN (:pending, :copying)');
});

test('the API knows the import machine and the copier and may start and invoke them only', () => {
  control.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-api',
    Environment: {
      Variables: Match.objectLike({
        CEAP_IMPORT_STATE_MACHINE: Match.stringLikeRegexp('stateMachine:ceap-test-import$'),
        CEAP_COPIER_FUNCTION: 'ceap-test-copier',
        CEAP_COPIER_ROLE_ARN: 'arn:aws:iam::123456789012:role/ceap-test-copier',
        CEAP_OPEN_BUCKETS: '[{"bucket":"noaa-ghcn-pds","region":"us-east-1"}]',
        CEAP_SOURCE_ACCOUNTS: '111122223333',
      }),
    },
  });
  control.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'ceap-test-copier', Timeout: 900, MemorySize: 1024 });
});

test('the ingest role reads imports/ of the landing bucket', () => {
  const policies = JSON.stringify(data.findResources('AWS::IAM::Policy'));
  expect(policies).toContain('/imports/*');
});

test('the landing bucket drops import copies after 7 days and old versions after 1 day', () => {
  foundation.hasResourceProperties('AWS::S3::Bucket', {
    BucketName: 'ceap-test-landing-123456789012',
    LifecycleConfiguration: {
      Rules: Match.arrayWith([
        Match.objectLike({ Id: 'imports', Prefix: 'imports/', ExpirationInDays: 7, NoncurrentVersionExpiration: { NoncurrentDays: 1 }, AbortIncompleteMultipartUpload: { DaysAfterInitiation: 2 } }),
        Match.objectLike({ Id: 'imports-markers', Prefix: 'imports/', ExpiredObjectDeleteMarker: true }),
        Match.objectLike({ Id: 'uploads', Prefix: 'uploads/', ExpiredObjectDeleteMarker: true, NoncurrentVersionExpiration: { NoncurrentDays: 1 } }),
        Match.objectLike({ Id: 'logwork', Prefix: 'logwork/', ExpirationInDays: 2 }),
        Match.objectLike({ Id: 'logwork-markers', Prefix: 'logwork/', ExpiredObjectDeleteMarker: true }),
      ]),
    },
  });
});

test('a URL import with a SHA-256 is verified by a Lambda that runs as the ingest role, then ingested', () => {
  control.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-verify',
    Role: { 'Fn::Join': ['', ['arn:', { Ref: 'AWS::Partition' }, ':iam::123456789012:role/ceap-test-glue-ingest-eu-west-1']] },
  });
  expect(imports.States.SettleCopy.Next).toBe('PickVerify');
  expect(JSON.stringify(imports.States.PickVerify)).toContain('$source.sha256');
  expect(imports.States.VerifyChecksum.Next).toBe('StartIngest');
  const roles = data.findResources('AWS::IAM::Role', { Properties: { RoleName: 'ceap-test-glue-ingest-eu-west-1' } });
  const trust = JSON.stringify(Object.values(roles)[0].Properties.AssumeRolePolicyDocument);
  expect(trust).toContain('lambda.amazonaws.com');
  expect(trust).toContain('glue.amazonaws.com');
});
