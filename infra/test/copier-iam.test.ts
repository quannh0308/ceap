import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const control = Template.fromStack(buildStacks(new App()).control);

interface Statement {
  Action: string | string[];
  Resource: unknown;
  Condition?: Record<string, Record<string, unknown>>;
}

function copierStatements(): Statement[] {
  const roles = control.findResources('AWS::IAM::Role', { Properties: { RoleName: 'ceap-test-copier' } });
  const roleId = Object.keys(roles)[0];
  const policies = Object.values(control.findResources('AWS::IAM::Policy')).filter((p) =>
    JSON.stringify(p.Properties.Roles).includes(roleId),
  );
  return policies.flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
}

const statements = copierStatements();
const actions = (s: Statement) => (Array.isArray(s.Action) ? s.Action : [s.Action]);
const text = (v: unknown) => JSON.stringify(v);

test('the copier reads any bucket only in the listed accounts', () => {
  const wide = statements.filter((s) => s.Resource === '*' && actions(s).includes('s3:GetObject'));
  expect(wide).toHaveLength(1);
  expect(wide[0].Condition).toEqual({ StringEquals: { 'aws:ResourceAccount': ['111122223333'] } });
});

test('the copier reads the listed open buckets by ARN', () => {
  const open = statements.find((s) => text(s.Resource).includes('arn:aws:s3:::noaa-ghcn-pds/*'));
  expect(open && actions(open)).toEqual(['s3:GetObject', 's3:GetObjectVersion', 's3:ListBucket']);
});

test('the copier has no read on any landing object', () => {
  for (const s of statements) {
    const onLanding = text(s.Resource).includes('landingBucket') || text(s.Resource).includes('ceap-test-landing');
    if (onLanding) {
      expect(actions(s)).not.toContain('s3:GetObject');
      expect(actions(s)).not.toContain('s3:GetObjectVersion');
    }
  }
});

test('the copier writes landing imports/ only and lists it with a prefix condition', () => {
  const writes = statements.filter((s) => actions(s).includes('s3:PutObject'));
  expect(writes).toHaveLength(1);
  expect(text(writes[0].Resource)).toContain('/imports/*');
  const list = statements.find((s) => actions(s).includes('s3:ListBucket') && s.Condition?.StringLike);
  expect(list?.Condition).toEqual({ StringLike: { 's3:prefix': ['imports/*'] } });
});

test('the copier uses the stage key only for the landing bucket', () => {
  const key = statements.find((s) => actions(s).includes('kms:GenerateDataKey'));
  expect(key?.Condition?.StringEquals).toHaveProperty(['kms:EncryptionContext:aws:s3:arn']);
  const decrypt = statements.find((s) => text(s.Resource).includes('111122223333:key'));
  expect(decrypt?.Condition).toEqual({ StringLike: { 'kms:ViaService': 's3.*.amazonaws.com' } });
});

test('the copier has no rights on tables, the personal bucket or secrets, and reads only the log ledger of the state table', () => {
  const all = statements.flatMap(actions);
  for (const banned of ['s3tables:', 'secretsmanager:', 'glue:', 'athena:']) {
    expect(all.filter((a) => a.startsWith(banned))).toEqual([]);
  }
  const state = statements.filter((s) => actions(s).some((a) => a.startsWith('dynamodb:')));
  expect(state).toHaveLength(1);
  expect(actions(state[0]).sort()).toEqual(['dynamodb:GetItem', 'dynamodb:Query']);
  expect(state[0].Condition).toEqual({ 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['LOGBM#*', 'LOGFILE#*'] } });
  expect(text(statements)).not.toContain('personal');
});
