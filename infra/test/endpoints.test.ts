import { RemovalPolicy, Stack, Validations } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as s3 from 'aws-cdk-lib/aws-s3';
import { Endpoints, endpointsArn } from '../lib/endpoints';
import { SageMakerNetwork } from '../lib/sm-network';
import { env, expectNagClean, fakeApiAsset, newCheckedApp, testConfig } from './helpers';

const app = newCheckedApp();
const stack = new Stack(app, 'Serving', { env });
const key = new kms.Key(stack, 'Key', { enableKeyRotation: true });
const artifacts = new s3.Bucket(stack, 'Artifacts', { enforceSSL: true });
Validations.of(artifacts).acknowledge({ id: 'AwsSolutions-S1', reason: 'A test fixture bucket.' });
const code = lambda.Code.fromAsset(fakeApiAsset());
const fn = (id: string, name: string) => new lambda.Function(stack, id, { functionName: name, runtime: lambda.Runtime.PROVIDED_AL2023, handler: 'bootstrap', code });
const blockRun = fn('BlockRun', 'ceap-test-blockrun');
const events = fn('Events', 'ceap-test-recipe-events');
for (const f of [blockRun, events]) Validations.of(f).acknowledge({ id: 'AwsSolutions-IAM4', reason: 'test fixture' }, { id: 'AwsSolutions-IAM5', reason: 'test fixture' }, { id: 'AwsSolutions-L1', reason: 'test fixture' });
const network = new SageMakerNetwork(stack, 'Network', { config: testConfig });
new Endpoints(stack, 'Endpoints', { config: testConfig, key, artifacts, code, network, blockRun, recipeEvents: events, removalPolicy: RemovalPolicy.DESTROY });
expectNagClean(app);
const template = Template.fromStack(stack);

const statement = (s: object) => template.hasResourceProperties('AWS::IAM::Policy', { PolicyDocument: { Statement: Match.arrayWith([Match.objectLike(s)]) } });

test('without its Lambda code the construct adds nothing, so today stacks synth as before', () => {
  const empty = new Stack(newCheckedApp(), 'Empty', { env });
  new Endpoints(empty, 'Endpoints', { config: testConfig });
  expect(Object.keys(Template.fromStack(empty).toJSON().Resources ?? {})).toHaveLength(0);
});

test('the endpoints function runs every 15 minutes and at the start of each UTC day', () => {
  template.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'ceap-test-endpoints', ReservedConcurrentExecutions: Match.absent(),
    Environment: { Variables: Match.objectLike({ CEAP_GATE_FUNCTION: 'ceap-test-gate', CEAP_SM_IMAGES: Match.stringLikeRegexp('pytorch-inference-cpu') }) } });
  template.hasResourceProperties('AWS::Events::Rule', { ScheduleExpression: 'rate(15 minutes)', Targets: [Match.objectLike({ Input: '{"check":"all"}' })] });
  template.hasResourceProperties('AWS::Events::Rule', { ScheduleExpression: 'cron(1 0 * * ? *)', Targets: [Match.objectLike({ Input: '{"check":"daily"}' })] });
  expect(endpointsArn(testConfig)).toBe('arn:aws:lambda:eu-west-1:123456789012:function:ceap-test-endpoints');
});

test('it changes only the stage endpoints, passes only family roles to SageMaker and reserves at the gate', () => {
  statement({ Sid: 'Endpoints', Resource: [Match.stringLikeRegexp(':model/ceap-test-\\*$'), Match.stringLikeRegexp('endpoint-config/ceap-test-\\*$'), Match.stringLikeRegexp(':endpoint/ceap-test-\\*$')] });
  statement({ Sid: 'PassFamilyRole', Action: 'iam:PassRole', Resource: Match.stringLikeRegexp('role/ceap/test/sm/\\*$'),
    Condition: { StringEquals: { 'iam:PassedToService': 'sagemaker.amazonaws.com' } } });
  statement({ Sid: 'RollbackAlarms', Resource: Match.stringLikeRegexp('alarm:ceap-test-\\*$') });
  statement({ Sid: 'ReserveHours', Action: 'lambda:InvokeFunction' });
  statement({ Sid: 'WriteServingCopies', Action: ['s3:PutObject', 's3:AbortMultipartUpload'] });
  statement({ Sid: 'EndpointRecords', Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['RECIPE#*'] } } });
  statement({ Sid: 'RepairReadCopies', Action: ['dynamodb:UpdateItem', 'dynamodb:DeleteItem'],
    Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['MODEL#*'] } } });
  const policies = JSON.stringify(template.findResources('AWS::IAM::Policy'));
  expect(policies).not.toContain('sagemaker:*');
  expect(policies).not.toContain('"iam:PassRole","Resource":"*"');
});

test('the serve job may run a transform and write only online items, and the lane may embed with one model', () => {
  statement({ Sid: 'ServeTransform', Resource: [Match.stringLikeRegexp(':model/ceap-test-\\*$'), Match.stringLikeRegexp('transform-job/ceap-test-\\*$')] });
  statement({ Sid: 'ServeOnlineItems', Condition: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': Match.arrayWith(['FEATURES#*']) } } });
  template.hasResourceProperties('AWS::IAM::Policy', { Roles: ['ceap-test-glue-eu-west-1'] });
  statement({ Sid: 'EmbedEventText', Action: 'bedrock:InvokeModel', Resource: Match.stringLikeRegexp('foundation-model/amazon.titan-embed-text-v2:0$') });
  statement({ Sid: 'InvokeEndpoints', Action: 'lambda:InvokeFunction' });
  template.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'ceap-test-blockrun', Environment: { Variables: Match.objectLike({ CEAP_ENDPOINTS_FUNCTION: 'ceap-test-endpoints' }) } });
});
