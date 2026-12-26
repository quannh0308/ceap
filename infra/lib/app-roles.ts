import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import { Validations } from 'aws-cdk-lib';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

/** APP_RUNS_PREFIX holds each install's run inputs and outputs, as app-runs/<install>/<run>/; nothing else of the bucket is an app's. */
export const APP_RUNS_PREFIX = 'app-runs';
/** APP_ENDPOINT_TAG is the tag an owner puts on an endpoint to let CEAP call it; CEAP's own endpoints never carry it. */
export const APP_ENDPOINT_TAG = 'ceap-app';

export interface AppRolesProps {
  config: StageConfig;
  /** blockRun reconciles each install's role and calls an app's endpoint. */
  blockRun?: lambda.Function;
  /** machines start the app training jobs; each gets the network isolation deny. */
  machines?: sfn.StateMachine[];
  artifacts?: s3.IBucket;
  key?: kms.IKey;
}

export function appBoundaryName(config: StageConfig): string {
  return `ceap-${config.stage}-app-boundary`;
}

export function appRolePathArn(config: StageConfig): string {
  return `arn:aws:iam::${config.account}:role/ceap/${config.stage}/app/*`;
}

export function appJobArn(config: StageConfig): string {
  return `arn:aws:sagemaker:${config.region}:${config.account}:training-job/ceap-${config.stage}-app-*`;
}

/**
 * AppRoles is what keeps a customer's SageMaker app to its own install: a permissions boundary every install role
 * carries, the blockrun grant that creates install roles only under that boundary and path, the deny that refuses an
 * app training job without network isolation, and the call of an owner's tagged endpoint with no lifecycle action.
 * The install roles themselves are made at run time, one per uploaded bundle, by blockrun.
 */
export class AppRoles extends Construct {
  readonly boundary?: iam.ManagedPolicy;

  constructor(scope: Construct, id: string, readonly props: AppRolesProps) {
    super(scope, id);
    const { config, blockRun, machines, artifacts, key } = props;
    if (!blockRun || !machines || !artifacts || !key) {
      return;
    }
    this.boundary = this.buildBoundary(config, artifacts, key);
    this.grantBroker(blockRun, config, this.boundary, artifacts);
    blockRun.addEnvironment('CEAP_APP_BOUNDARY_ARN', this.boundary.managedPolicyArn);
    blockRun.addEnvironment('CEAP_DATA_KEY_ARN', key.keyArn);
    machines.forEach((m) => denyOpenAppJobs(m, config));
  }

  /** buildBoundary is the most any install role may do; each role's own policy narrows it to its own prefix. */
  private buildBoundary(config: StageConfig, artifacts: s3.IBucket, key: kms.IKey): iam.ManagedPolicy {
    const boundary = new iam.ManagedPolicy(this, 'Boundary', {
      managedPolicyName: appBoundaryName(config),
      statements: [
        new iam.PolicyStatement({ sid: 'AppRuns', actions: ['s3:GetObject', 's3:PutObject'], resources: [artifacts.arnForObjects(`${APP_RUNS_PREFIX}/*`)] }),
        new iam.PolicyStatement({ sid: 'ListAppRuns', actions: ['s3:ListBucket'], resources: [artifacts.bucketArn],
          conditions: { StringLike: { 's3:prefix': `${APP_RUNS_PREFIX}/*` } } }),
        new iam.PolicyStatement({ sid: 'DataKeyOnAppRuns', actions: ['kms:Decrypt', 'kms:GenerateDataKey'], resources: [key.keyArn],
          conditions: { StringEquals: { 'kms:ViaService': `s3.${config.region}.amazonaws.com` },
            StringLike: { 'kms:EncryptionContext:aws:s3:arn': [artifacts.bucketArn, artifacts.arnForObjects(`${APP_RUNS_PREFIX}/*`)] } } }),
        new iam.PolicyStatement({ sid: 'PullImages', actions: ['ecr:BatchGetImage', 'ecr:GetDownloadUrlForLayer'],
          resources: [`arn:aws:ecr:${config.region}:${config.account}:repository/*`] }),
        new iam.PolicyStatement({ sid: 'EcrToken', actions: ['ecr:GetAuthorizationToken'], resources: ['*'] }),
        new iam.PolicyStatement({ sid: 'JobLogs', actions: ['logs:CreateLogGroup', 'logs:CreateLogStream', 'logs:PutLogEvents', 'logs:DescribeLogStreams'],
          resources: [`arn:aws:logs:${config.region}:${config.account}:log-group:/aws/sagemaker/TrainingJobs:*`] }),
        new iam.PolicyStatement({ sid: 'JobMetrics', actions: ['cloudwatch:PutMetricData'], resources: ['*'],
          conditions: { StringEquals: { 'cloudwatch:namespace': '/aws/sagemaker/TrainingJobs' } } }),
      ],
    });
    Validations.of(boundary).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'The boundary caps every install role at app-runs/; each role narrows it to its own install prefix. ECR token and metrics need *.' });
    return boundary;
  }

  /** grantBroker lets blockrun create and update install roles only on the app path and only with the boundary set. */
  private grantBroker(blockRun: lambda.Function, config: StageConfig, boundary: iam.ManagedPolicy, artifacts: s3.IBucket): void {
    const withBoundary = { StringEquals: { 'iam:PermissionsBoundary': boundary.managedPolicyArn } };
    blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'CreateAppRoles', actions: ['iam:CreateRole', 'iam:PutRolePolicy'],
      resources: [appRolePathArn(config)], conditions: withBoundary }));
    blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'ReadAndTagAppRoles', actions: ['iam:GetRole', 'iam:TagRole'], resources: [appRolePathArn(config)] }));
    blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'KeepAppBoundary', effect: iam.Effect.DENY,
      actions: ['iam:DeleteRolePermissionsBoundary', 'iam:PutRolePermissionsBoundary', 'iam:AttachRolePolicy', 'iam:UpdateAssumeRolePolicy'],
      resources: [appRolePathArn(config)] }));
    buildEndpointCallStatements(config).forEach((st) => blockRun.addToRolePolicy(st));
    blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'WriteEndpointReplies', actions: ['s3:PutObject'],
      resources: [artifacts.arnForObjects('block-out/*')] }));
    blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'ReadWindowExports', actions: ['s3:GetObject'],
      resources: [artifacts.arnForObjects('sagemaker/*')] }));
    blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'ListWindowExports', actions: ['s3:ListBucket'], resources: [artifacts.bucketArn],
      conditions: { StringLike: { 's3:prefix': 'sagemaker/*' } } }));
    blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'ReadAppOutputs', actions: ['s3:GetObject'],
      resources: [artifacts.arnForObjects(`${APP_RUNS_PREFIX}/*`)] }));
    blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'WriteAppScores', actions: ['s3:PutObject', 's3:AbortMultipartUpload'],
      resources: [artifacts.arnForObjects('sagemaker/*/candidates/*/scores/*')] }));
    blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'CopyIntoAppRuns', actions: ['s3:PutObject'],
      resources: [artifacts.arnForObjects(`${APP_RUNS_PREFIX}/*`)] }));
    Validations.of(blockRun.role ?? blockRun).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Install roles are made at run time under role/ceap/<stage>/app/ with the app boundary; owner endpoints are matched by their ceap-app tag.' });
  }
}

/** buildEndpointCallStatements let a function call an owner's endpoint tagged ceap-app, never CEAP's own: the API runs the contract call at upload and recipe save, blockrun scores through it. */
export function buildEndpointCallStatements(config: StageConfig): iam.PolicyStatement[] {
  const endpoints = `arn:aws:sagemaker:${config.region}:${config.account}:endpoint`;
  return [
    new iam.PolicyStatement({ sid: 'CallOwnerEndpoints', actions: ['sagemaker:InvokeEndpoint'], resources: [`${endpoints}/*`],
      conditions: { Null: { [`aws:ResourceTag/${APP_ENDPOINT_TAG}`]: 'false' } } }),
    new iam.PolicyStatement({ sid: 'NeverCallCeapEndpoints', effect: iam.Effect.DENY, actions: ['sagemaker:InvokeEndpoint'], resources: [`${endpoints}/ceap-*`] }),
  ];
}

/** denyOpenAppJobs refuses an app training job that is not network isolated, whatever role or request starts it. */
export function denyOpenAppJobs(machine: sfn.StateMachine, config: StageConfig): void {
  machine.addToRolePolicy(new iam.PolicyStatement({ sid: 'AppJobsAreIsolated', effect: iam.Effect.DENY, actions: ['sagemaker:CreateTrainingJob'],
    resources: [appJobArn(config)], conditions: { Bool: { 'sagemaker:NetworkIsolation': 'false' } } }));
  machine.addToRolePolicy(new iam.PolicyStatement({ sid: 'AppJobsNameIsolation', effect: iam.Effect.DENY, actions: ['sagemaker:CreateTrainingJob'],
    resources: [appJobArn(config)], conditions: { Null: { 'sagemaker:NetworkIsolation': 'true' } } }));
}
