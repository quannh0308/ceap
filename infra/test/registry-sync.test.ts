import { RemovalPolicy, Stack, Validations } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as s3 from 'aws-cdk-lib/aws-s3';
import { RegistrySync, registrySyncArn } from '../lib/registry-sync';
import { env, expectNagClean, fakeApiAsset, newCheckedApp, testConfig } from './helpers';

const app = newCheckedApp();
const stack = new Stack(app, 'Registry', { env });
const key = new kms.Key(stack, 'Key', { enableKeyRotation: true });
const artifacts = new s3.Bucket(stack, 'Artifacts', { enforceSSL: true });
Validations.of(artifacts).acknowledge({ id: 'AwsSolutions-S1', reason: 'A test fixture bucket.' });
new RegistrySync(stack, 'RegistrySync', { config: testConfig, key, artifacts, code: lambda.Code.fromAsset(fakeApiAsset()), removalPolicy: RemovalPolicy.DESTROY });
expectNagClean(app);
const template = Template.fromStack(stack);

const statement = (s: object) => template.hasResourceProperties('AWS::IAM::Policy', { PolicyDocument: { Statement: Match.arrayWith([Match.objectLike(s)]) } });

test('the sync is one function run after each move and once a day', () => {
  template.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'ceap-test-registry-sync', ReservedConcurrentExecutions: Match.absent() });
  template.hasResourceProperties('AWS::Events::Rule', { ScheduleExpression: 'cron(30 3 * * ? *)', Targets: [Match.objectLike({ Input: '{"check":"daily"}' })] });
  expect(registrySyncArn(testConfig)).toBe('arn:aws:lambda:eu-west-1:123456789012:function:ceap-test-registry-sync');
});

test('it may change only the stage packages and write only the family check record', () => {
  statement({
    Sid: 'ModelPackages', Action: Match.arrayWith(['sagemaker:CreateModelPackage', 'sagemaker:UpdateModelPackage']),
    Resource: [Match.stringLikeRegexp('model-package-group/ceap-test-\\*$'), Match.stringLikeRegexp('model-package/ceap-test-\\*/\\*$')],
  });
  statement({ Sid: 'RegistryCheckRecord', Action: ['dynamodb:PutItem', 'dynamodb:UpdateItem'], Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['RECIPES#*'] } } });
  statement({ Sid: 'LinkVersionPackage', Action: 'dynamodb:UpdateItem',
    Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['RECIPE#*'] }, 'ForAllValues:StringEquals': { 'dynamodb:Attributes': ['pk', 'sk', 'packageArn'] } } });
  statement({ Sid: 'ReadTrainingJobs', Action: 'sagemaker:DescribeTrainingJob', Resource: Match.stringLikeRegexp('training-job/ceap-test-\\*$') });
  statement({ Sid: 'ReadModelArchives', Action: 's3:GetObject' });
  expect(JSON.stringify(template.findResources('AWS::IAM::Policy'))).toContain('/app-runs/*');
  const policies = JSON.stringify(template.findResources('AWS::IAM::Policy'));
  expect(policies).not.toContain('sagemaker:*');
  expect(policies).not.toContain('DeleteModelPackage');
});
