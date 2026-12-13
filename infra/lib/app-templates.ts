import { Aws, Validations } from 'aws-cdk-lib';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as s3deploy from 'aws-cdk-lib/aws-s3-deployment';
import { Construct } from 'constructs';
import { APP_CODE_PREFIX, APP_TEMPLATE_FILE, LambdaApp, appSecretPrefix, synthAppTemplate } from './app-stack';
import { StageConfig } from './stage-config';
import { acknowledgeDeploymentLambda } from './web-config';

export interface AppTemplatesProps {
  config: StageConfig;
  artifacts: s3.IBucket;
  key: kms.IKey;
  version: string;
  appsAsset: string;
  apps: LambdaApp[];
}

export function appDeployerName(config: StageConfig): string {
  return `ceap-${config.stage}-app-deployer`;
}

export function buildAppArns(config: StageConfig) {
  const prefix = `ceap-${config.stage}-app-`;
  return {
    stacks: `arn:${Aws.PARTITION}:cloudformation:${config.region}:${config.account}:stack/${prefix}*/*`,
    functions: `arn:${Aws.PARTITION}:lambda:${config.region}:${config.account}:function:${prefix}*`,
    roles: `arn:${Aws.PARTITION}:iam::${config.account}:role/${prefix}*`,
    tables: `arn:${Aws.PARTITION}:dynamodb:${config.region}:${config.account}:table/${prefix}*`,
    logs: `arn:${Aws.PARTITION}:logs:${config.region}:${config.account}:log-group:/aws/lambda/${prefix}*`,
    secrets: `arn:${Aws.PARTITION}:secretsmanager:${config.region}:${config.account}:secret:${appSecretPrefix(config.stage, '*')}*`,
    signingKeys: `arn:${Aws.PARTITION}:secretsmanager:${config.region}:${config.account}:secret:${appSecretPrefix(config.stage, '*')}signing-key-*`,
    vectors: `arn:${Aws.PARTITION}:s3vectors:${config.region}:${config.account}:bucket/${prefix}*`,
    schedules: `arn:${Aws.PARTITION}:scheduler:${config.region}:${config.account}:schedule/default/${prefix}*`,
    api: `arn:${Aws.PARTITION}:lambda:${config.region}:${config.account}:function:ceap-${config.stage}-api`,
  };
}

export class AppTemplates extends Construct {
  readonly deployer: iam.Role;
  readonly connectorScheduler: iam.Role;
  readonly prefix: string;

  constructor(scope: Construct, id: string, props: AppTemplatesProps) {
    super(scope, id);
    this.prefix = `${APP_CODE_PREFIX}${props.version}/`;
    const sources = props.apps.map((app) => s3deploy.Source.jsonData(`${app.id}/${APP_TEMPLATE_FILE}`, synthAppTemplate(props.config.stage, app)));
    const deployment = new s3deploy.BucketDeployment(this, 'Publish', {
      sources: [...sources, s3deploy.Source.asset(props.appsAsset)],
      destinationBucket: props.artifacts,
      destinationKeyPrefix: this.prefix,
      prune: false,
    });
    acknowledgeDeploymentLambda(deployment);
    this.deployer = this.createDeployer(props);
    this.connectorScheduler = new iam.Role(this, 'ConnectorScheduler', {
      roleName: `ceap-${props.config.stage}-connector-scheduler-${props.config.region}`,
      assumedBy: new iam.ServicePrincipal('scheduler.amazonaws.com', { conditions: { StringEquals: { 'aws:SourceAccount': props.config.account } } }),
    });
  }

  private createDeployer(props: AppTemplatesProps): iam.Role {
    const arns = buildAppArns(props.config);
    const role = new iam.Role(this, 'Deployer', {
      roleName: `${appDeployerName(props.config)}-${props.config.region}`,
      assumedBy: new iam.ServicePrincipal('cloudformation.amazonaws.com'),
    });
    const statements = [
      new iam.PolicyStatement({ actions: ['lambda:CreateFunction', 'lambda:DeleteFunction', 'lambda:GetFunction', 'lambda:UpdateFunctionCode', 'lambda:UpdateFunctionConfiguration', 'lambda:TagResource'], resources: [arns.functions] }),
      new iam.PolicyStatement({
        actions: ['iam:CreateRole', 'iam:DeleteRole', 'iam:GetRole', 'iam:PutRolePolicy', 'iam:DeleteRolePolicy', 'iam:GetRolePolicy', 'iam:PassRole', 'iam:TagRole'],
        resources: [arns.roles],
      }),
      new iam.PolicyStatement({
        actions: ['dynamodb:CreateTable', 'dynamodb:DeleteTable', 'dynamodb:DescribeTable', 'dynamodb:UpdateTimeToLive', 'dynamodb:DescribeTimeToLive',
          'dynamodb:UpdateContinuousBackups', 'dynamodb:DescribeContinuousBackups', 'dynamodb:TagResource', 'dynamodb:ListTagsOfResource'],
        resources: [arns.tables],
      }),
      new iam.PolicyStatement({ actions: ['s3vectors:CreateVectorBucket', 's3vectors:DeleteVectorBucket', 's3vectors:GetVectorBucket'], resources: [arns.vectors] }),
      new iam.PolicyStatement({ actions: ['logs:CreateLogGroup', 'logs:DeleteLogGroup', 'logs:PutRetentionPolicy', 'logs:TagResource'], resources: [arns.logs] }),
      new iam.PolicyStatement({ actions: ['logs:DescribeLogGroups'], resources: [`arn:${Aws.PARTITION}:logs:${props.config.region}:${props.config.account}:log-group:*`] }),
      new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [props.artifacts.arnForObjects(`${APP_CODE_PREFIX}*`)] }),
      new iam.PolicyStatement({ actions: ['kms:Decrypt'], resources: [props.key.keyArn] }),
    ];
    statements.forEach((s) => role.addToPolicy(s));
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Wildcards cover only the ceap-<stage>-app- name prefix and the apps/ artifacts prefix.' });
    return role;
  }
}

export function buildAppApiStatements(config: StageConfig, deployerArn: string, artifacts: s3.IBucket, schedulerArn: string): iam.PolicyStatement[] {
  const arns = buildAppArns(config);
  return [
    new iam.PolicyStatement({ actions: ['scheduler:CreateSchedule', 'scheduler:UpdateSchedule', 'scheduler:DeleteSchedule'], resources: [arns.schedules] }),
    new iam.PolicyStatement({ actions: ['iam:PassRole'], resources: [schedulerArn], conditions: { StringEquals: { 'iam:PassedToService': 'scheduler.amazonaws.com' } } }),
    ...buildAppExecutorStatements(config),
    new iam.PolicyStatement({ actions: ['cloudformation:CreateStack', 'cloudformation:DeleteStack', 'cloudformation:DescribeStacks'], resources: [arns.stacks] }),
    new iam.PolicyStatement({ actions: ['iam:PassRole'], resources: [deployerArn] }),
    new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [artifacts.arnForObjects(`${APP_CODE_PREFIX}*`)] }),
    new iam.PolicyStatement({ actions: ['secretsmanager:CreateSecret', 'secretsmanager:RestoreSecret', 'secretsmanager:PutSecretValue', 'secretsmanager:DeleteSecret', 'secretsmanager:DescribeSecret'], resources: [arns.secrets] }),
  ];
}

export function buildAppExecutorStatements(config: StageConfig): iam.PolicyStatement[] {
  const arns = buildAppArns(config);
  return [
    new iam.PolicyStatement({ actions: ['lambda:InvokeFunction'], resources: [arns.functions] }),
    new iam.PolicyStatement({ actions: ['secretsmanager:GetSecretValue'], resources: [arns.signingKeys] }),
  ];
}
