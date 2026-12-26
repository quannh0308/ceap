import { App, Stack } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import { APP_ENDPOINT_TAG, AppRoles, appBoundaryName, buildEndpointCallStatements } from '../lib/app-roles';
import { env, testConfig } from './helpers';

type Statement = { Sid?: string; Effect: string; Action: string | string[]; Resource: unknown; Condition?: Record<string, Record<string, unknown>> };

function build(): { template: Template; roles: AppRoles } {
  const stack = new Stack(new App(), 'ceap-test-app-roles', { env });
  const blockRun = new lambda.Function(stack, 'BlockRun', { runtime: lambda.Runtime.NODEJS_22_X, handler: 'index.handler', code: lambda.Code.fromInline('exports.handler = async () => ({})') });
  const machine = new sfn.StateMachine(stack, 'Machine', { definitionBody: sfn.DefinitionBody.fromChainable(new sfn.Pass(stack, 'P')) });
  const artifacts = new s3.Bucket(stack, 'Artifacts');
  const key = new kms.Key(stack, 'Key');
  const roles = new AppRoles(stack, 'AppRoles', { config: testConfig, blockRun, machines: [machine], artifacts, key });
  return { template: Template.fromStack(stack), roles };
}

const { template } = build();
const text = (v: unknown) => JSON.stringify(v);
const actions = (s: Statement) => (Array.isArray(s.Action) ? s.Action : [s.Action]);
const statements = (): Statement[] => Object.values(template.findResources('AWS::IAM::Policy')).flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
const bySid = (sid: string) => statements().find((s) => s.Sid === sid) as Statement;

test('the boundary caps every install role at app-runs/, with the data key only for objects there', () => {
  const policies = template.findResources('AWS::IAM::ManagedPolicy', { Properties: { ManagedPolicyName: appBoundaryName(testConfig) } });
  const doc = Object.values(policies)[0].Properties.PolicyDocument.Statement as Statement[];
  expect(doc.every((s) => s.Effect === 'Allow')).toBe(true);
  const s3s = doc.filter((s) => actions(s).some((a) => a.startsWith('s3:')));
  for (const s of s3s) expect(text(s.Resource) + text(s.Condition)).toContain('app-runs/*');
  const kmsUse = doc.find((s) => s.Sid === 'DataKeyOnAppRuns') as Statement;
  expect(text(kmsUse.Condition)).toContain('kms:EncryptionContext:aws:s3:arn');
  expect(text(kmsUse.Condition)).toContain('app-runs/*');
  expect(text(kmsUse.Condition)).toContain(`s3.${testConfig.region}.amazonaws.com`);
  const all = doc.flatMap(actions);
  expect(all.some((a) => /^(iam|sts|secretsmanager|dynamodb|lambda|states|sagemaker|glue|athena):/.test(a))).toBe(false);
  expect(all).not.toContain('s3:*');
});

test('blockrun makes install roles only on the app path and only with the boundary', () => {
  const create = bySid('CreateAppRoles');
  expect(actions(create)).toEqual(['iam:CreateRole', 'iam:PutRolePolicy']);
  expect(actions(bySid('ReadAndTagAppRoles'))).toEqual(['iam:GetRole', 'iam:TagRole']);
  expect(create.Resource).toBe(`arn:aws:iam::${testConfig.account}:role/ceap/${testConfig.stage}/app/*`);
  expect(text(create.Condition?.StringEquals['iam:PermissionsBoundary'])).toContain('Boundary');
  const keep = bySid('KeepAppBoundary');
  expect(keep.Effect).toBe('Deny');
  expect(actions(keep)).toEqual(expect.arrayContaining(['iam:DeleteRolePermissionsBoundary', 'iam:PutRolePermissionsBoundary', 'iam:AttachRolePolicy']));
  const iamAllows = statements().filter((s) => s.Effect === 'Allow' && actions(s).some((a) => a.startsWith('iam:')));
  for (const s of iamAllows) expect(text(s.Resource)).toContain('/app/*');
  expect(statements().some((s) => s.Effect === 'Allow' && actions(s).includes('iam:PassRole'))).toBe(false);
});

test('an app training job without network isolation is denied to the machine', () => {
  const off = bySid('AppJobsAreIsolated');
  const absent = bySid('AppJobsNameIsolation');
  for (const s of [off, absent]) {
    expect(s.Effect).toBe('Deny');
    expect(actions(s)).toEqual(['sagemaker:CreateTrainingJob']);
    expect(s.Resource).toBe(`arn:aws:sagemaker:${testConfig.region}:${testConfig.account}:training-job/ceap-${testConfig.stage}-app-*`);
  }
  expect(off.Condition).toEqual({ Bool: { 'sagemaker:NetworkIsolation': 'false' } });
  expect(absent.Condition).toEqual({ Null: { 'sagemaker:NetworkIsolation': 'true' } });
});

test('blockrun calls an owner endpoint only when it is tagged and never creates, updates or deletes one', () => {
  const call = bySid('CallOwnerEndpoints');
  expect(actions(call)).toEqual(['sagemaker:InvokeEndpoint']);
  expect(call.Condition).toEqual({ Null: { [`aws:ResourceTag/${APP_ENDPOINT_TAG}`]: 'false' } });
  expect(text(bySid('ReadWindowExports').Resource)).toContain('/sagemaker/*');
  expect(text(bySid('ListWindowExports').Condition)).toContain('sagemaker/*');
  expect(text(bySid('ReadAppOutputs').Resource)).toContain('/app-runs/*');
  expect(text(bySid('WriteAppScores').Resource)).toContain('/sagemaker/*/candidates/*/scores/*');
  expect(actions(bySid('WriteAppScores'))).toEqual(['s3:PutObject', 's3:AbortMultipartUpload']);
  const never = bySid('NeverCallCeapEndpoints');
  expect(never.Effect).toBe('Deny');
  expect(never.Resource).toBe(`arn:aws:sagemaker:${testConfig.region}:${testConfig.account}:endpoint/ceap-*`);
  const replies = bySid('WriteEndpointReplies');
  expect(actions(replies)).toEqual(['s3:PutObject']);
  expect(text(replies.Resource)).toContain('/block-out/*');
  const lifecycle = statements().filter((s) => s.Effect === 'Allow').flatMap(actions).filter((a) => /^sagemaker:(Create|Update|Delete)(Endpoint|Model)/.test(a));
  expect(lifecycle).toEqual([]);
});

test('blockrun learns the boundary and the data key from its environment', () => {
  const fns = Object.values(template.findResources('AWS::Lambda::Function'));
  const vars = fns[0].Properties.Environment.Variables;
  expect(Object.keys(vars)).toEqual(expect.arrayContaining(['CEAP_APP_BOUNDARY_ARN', 'CEAP_DATA_KEY_ARN']));
});

test('without the stack wiring it adds no resource', () => {
  const stack = new Stack(new App(), 'ceap-test-app-roles-bare', { env });
  new AppRoles(stack, 'AppRoles', { config: testConfig });
  expect(Object.keys(Template.fromStack(stack).toJSON().Resources ?? {})).toEqual([]);
});

test('the API runs the contract call with the same owner-endpoint grant and the ceap- deny', () => {
  const sids = buildEndpointCallStatements(testConfig).map((st) => st.toStatementJson());
  expect(sids.map((s) => s.Sid)).toEqual(['CallOwnerEndpoints', 'NeverCallCeapEndpoints']);
  expect(sids.flatMap((s) => [s.Action].flat())).toEqual(['sagemaker:InvokeEndpoint', 'sagemaker:InvokeEndpoint']);
});
