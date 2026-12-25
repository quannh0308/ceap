import { Stack } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { SageMakerRoles, boundaryName } from '../lib/sagemaker-roles';
import { SageMakerTrain, pinnedImages } from '../lib/sagemaker-train';
import { SageMakerNetwork, SM_INTERFACE_ENDPOINTS } from '../lib/sm-network';
import { fakeApiAsset, newCheckedApp, testConfig } from './helpers';

const ACCOUNT = testConfig.account;
const ARTIFACTS = `ceap-${testConfig.stage}-artifacts-${ACCOUNT}`;

function build(): Template {
  const app = newCheckedApp();
  const stack = new Stack(app, 'Lane', { env: { account: ACCOUNT, region: testConfig.region } });
  const role = new iam.Role(stack, 'BlockRunRole', { assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
  const blockRun = new lambda.Function(stack, 'BlockRun', { role, runtime: lambda.Runtime.PROVIDED_AL2023, handler: 'bootstrap', code: lambda.Code.fromAsset(fakeApiAsset()) });
  const network = new SageMakerNetwork(stack, 'Net', { config: testConfig });
  const train = new SageMakerTrain(stack, 'Train', { config: testConfig, blockRun });
  new SageMakerRoles(stack, 'Roles', { config: testConfig, train, network, blockRun, brokerCode: lambda.Code.fromAsset(fakeApiAsset()) });
  return Template.fromStack(stack);
}

const template = build();

test('SageMaker jobs run in isolated subnets with every endpoint they need and no route to the internet', () => {
  template.resourceCountIs('AWS::EC2::InternetGateway', 0);
  template.resourceCountIs('AWS::EC2::NatGateway', 0);
  template.resourceCountIs('AWS::EC2::VPCEndpoint', SM_INTERFACE_ENDPOINTS.length + 1);
  template.hasResourceProperties('AWS::EC2::VPCEndpoint', { VpcEndpointType: 'Gateway' });
  for (const name of SM_INTERFACE_ENDPOINTS) {
    template.hasResourceProperties('AWS::EC2::VPCEndpoint', { ServiceName: `com.amazonaws.${testConfig.region}.${name}`, PrivateDnsEnabled: true });
  }
});

test('the broker makes roles only on the stage SageMaker path and only under the boundary', () => {
  template.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: { Statement: Match.arrayWith([Match.objectLike({
      Action: 'iam:CreateRole', Resource: `arn:aws:iam::${ACCOUNT}:role/ceap/${testConfig.stage}/sm/*`,
      Condition: { StringEquals: { 'iam:PermissionsBoundary': Match.anyValue() } },
    })]) },
  });
  const policies = JSON.stringify(template.findResources('AWS::IAM::Policy'));
  expect(policies).not.toMatch(/iam:(AttachRolePolicy|DeleteRolePermissionsBoundary|PutRolePermissionsBoundary|PassRole)/);
});

test('the boundary caps a family role at stage prefixes and grants no IAM, no STS and no other bucket', () => {
  const boundary = Object.values(template.findResources('AWS::IAM::ManagedPolicy')).find((p) => p.Properties.ManagedPolicyName === boundaryName(testConfig));
  const text = JSON.stringify(boundary);
  expect(text).not.toMatch(/"iam:|"sts:|arn:aws:s3:::\*/);
  expect(text).toContain(`${ARTIFACTS}/sagemaker/*`);
  expect(text).toContain(`${ARTIFACTS}/models/*`);
  expect(text).toContain('cloudwatch:DescribeAlarms');
});

test('the block Lambda gets the network, the broker, the code, the cache and only pinned images', () => {
  const fn = Object.values(template.findResources('AWS::Lambda::Function')).find((f) => f.Properties.Environment?.Variables?.CEAP_SM_IMAGES);
  const env = fn!.Properties.Environment.Variables;
  for (const k of ['CEAP_SM_SUBNETS', 'CEAP_SM_SECURITY_GROUPS', 'CEAP_SM_BROKER', 'CEAP_SM_CODE_URI', 'CEAP_SM_CACHE']) {
    expect(env[k]).toBeDefined();
  }
  for (const uri of Object.values(pinnedImages())) {
    expect(uri).toMatch(/@sha256:[0-9a-f]{64}$/);
  }
});

test('the model cache is filled by a build project off the host, writing only the cache prefix', () => {
  template.hasResourceProperties('AWS::CodeBuild::Project', { Name: `ceap-${testConfig.stage}-sm-cache` });
  template.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: { Statement: Match.arrayWith([Match.objectLike({
      Action: ['s3:PutObject', 's3:GetObject', 's3:DeleteObject'], Resource: `arn:aws:s3:::${ARTIFACTS}/model-cache/*`,
    })]) },
  });
});
