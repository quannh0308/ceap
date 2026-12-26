import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import { Construct } from 'constructs';
import { gateArn, gateName } from './gate-state';
import { ONLINE_PREFIXES, stateTableName } from './ingest-jobs';
import { pinnedImages } from './sagemaker-train';
import { SageMakerNetwork } from './sm-network';
import { StageConfig } from './stage-config';

export const ENDPOINTS_TIMEOUT_SECONDS = 300;
export const ENDPOINTS_CHECK_MINUTES = 15;
/** The endpoints Lambda streams a model archive into its serving copy in 32 MB parts. */
export const ENDPOINTS_MEMORY_MB = 512;
/** The Bedrock model a recipe's text embedding uses per event; the batch embeds with the same one. */
export const EVENT_EMBEDDING_MODEL = 'amazon.titan-embed-text-v2:0';

export function endpointsName(config: StageConfig): string {
  return `ceap-${config.stage}-endpoints`;
}

export function endpointsArn(config: StageConfig): string {
  return `arn:aws:lambda:${config.region}:${config.account}:function:${endpointsName(config)}`;
}

/** glueRoleName is the role the recipe Glue job, and so its serve entry, runs as. */
export function glueRoleName(config: StageConfig): string {
  return `ceap-${config.stage}-glue-${config.region}`;
}

export interface EndpointsProps {
  config: StageConfig;
  /** The parts below come with the endpoints Lambda; without code the construct adds no resource, as before. */
  key?: kms.IKey;
  artifacts?: s3.IBucket;
  code?: lambda.Code;
  network?: SageMakerNetwork;
  blockRun?: lambda.IFunction;
  recipeEvents?: lambda.IFunction;
  removalPolicy?: RemovalPolicy;
}

/**
 * Endpoints is the serving of SageMaker-trained versions: the endpoints Lambda that keeps one endpoint per recipe
 * whose live champion is a network and whose score block serves online, every 15 minutes and after each move; the
 * grants of the batch serve job; and the event lane's reads of the online feature items and its embedding model.
 */
export class Endpoints extends Construct {
  readonly fn?: lambda.Function;

  constructor(scope: Construct, id: string, readonly props: EndpointsProps) {
    super(scope, id);
    if (!props.code || !props.key || !props.artifacts) {
      return;
    }
    this.fn = this.createFunction(props, props.code, props.key, props.artifacts);
    this.schedule(this.fn);
    if (props.blockRun) {
      this.grantBlockRun(props.blockRun);
    }
    if (props.recipeEvents) {
      this.grantRecipeEvents(props.recipeEvents);
    }
    this.grantServeJob(props.artifacts);
  }

  private createFunction(props: EndpointsProps, code: lambda.Code, key: kms.IKey, artifacts: s3.IBucket): lambda.Function {
    const { config } = props;
    const name = endpointsName(config);
    const logGroup = new logs.LogGroup(this, 'Logs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    const role = new iam.Role(this, 'Role', { roleName: name, assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    for (const st of endpointsStatements(config)) role.addToPolicy(st);
    for (const st of servingCopyStatements(artifacts)) role.addToPolicy(st);
    role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [`${logGroup.logGroupArn}:*`] }));
    key.grantEncryptDecrypt(role);
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'SageMaker resources are named ceap-<stage>-*, family roles live under role/ceap/<stage>/sm/, and the list, quota, scaling and alarm-describe calls take no resource; Application Auto Scaling checks the caller may put and delete alarms on any resource before it makes its target-tracking alarms.' });
    const env: Record<string, string> = {
      CEAP_STAGE: config.stage, CEAP_TABLE_NAME: stateTableName(config), CEAP_ARTIFACTS_BUCKET: artifacts.bucketName,
      CEAP_GATE_FUNCTION: gateName(config), CEAP_SM_IMAGES: JSON.stringify(pinnedImages()),
    };
    if (props.network) {
      env.CEAP_SM_SUBNETS = props.network.subnetIds.join(',');
      env.CEAP_SM_SECURITY_GROUPS = props.network.securityGroupIds.join(',');
    }
    return new lambda.Function(this, 'Function', {
      functionName: name, runtime: lambda.Runtime.PROVIDED_AL2023, architecture: lambda.Architecture.ARM_64, handler: 'bootstrap', code, role,
      memorySize: ENDPOINTS_MEMORY_MB, timeout: Duration.seconds(ENDPOINTS_TIMEOUT_SECONDS), logGroup, tracing: lambda.Tracing.ACTIVE, environment: env,
    });
  }

  private schedule(fn: lambda.Function): void {
    new events.Rule(this, 'Check', {
      ruleName: `${fn.functionName}-check`,
      schedule: events.Schedule.rate(Duration.minutes(ENDPOINTS_CHECK_MINUTES)),
      targets: [new targets.LambdaFunction(fn, { event: events.RuleTargetInput.fromObject({ check: 'all' }), retryAttempts: 2 })],
    });
    new events.Rule(this, 'Daily', {
      ruleName: `${fn.functionName}-daily`,
      schedule: events.Schedule.cron({ minute: '1', hour: '0' }),
      targets: [new targets.LambdaFunction(fn, { event: events.RuleTargetInput.fromObject({ check: 'daily' }), retryAttempts: 2 })],
    });
  }

  /** The block runner asks the endpoints Lambda to follow a move and reads the training job of a version it serves. */
  private grantBlockRun(blockRun: lambda.IFunction): void {
    const { config } = this.props;
    blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'InvokeEndpoints', actions: ['lambda:InvokeFunction'], resources: [endpointsArn(config)] }));
    for (const st of servingCopyStatements(this.props.artifacts!)) blockRun.addToRolePolicy(st);
    blockRun.addToRolePolicy(new iam.PolicyStatement({ sid: 'ReadServedTrainingJobs', actions: ['sagemaker:DescribeTrainingJob'],
      resources: [`arn:aws:sagemaker:${config.region}:${config.account}:training-job/ceap-${config.stage}-*`] }));
    if (blockRun instanceof lambda.Function) {
      blockRun.addEnvironment('CEAP_ENDPOINTS_FUNCTION', endpointsName(config));
    }
  }

  /** The event lane reads a version's online feature items and embeds a text with the batch's model. */
  private grantRecipeEvents(fn: lambda.IFunction): void {
    const { config } = this.props;
    fn.addToRolePolicy(new iam.PolicyStatement({ sid: 'EmbedEventText', actions: ['bedrock:InvokeModel'],
      resources: [`arn:aws:bedrock:${config.region}::foundation-model/${EVENT_EMBEDDING_MODEL}`] }));
  }

  /** The recipe Glue job's serve entry writes the online feature items and runs a network's CPU Batch Transform. */
  private grantServeJob(artifacts: s3.IBucket): void {
    const { config } = this.props;
    const sm = `arn:aws:sagemaker:${config.region}:${config.account}`;
    const table = `arn:aws:dynamodb:${config.region}:${config.account}:table/${stateTableName(config)}`;
    const role = iam.Role.fromRoleName(this, 'GlueRole', glueRoleName(config), { mutable: true });
    const policy = new iam.Policy(this, 'ServeJob', {
      statements: [
        new iam.PolicyStatement({ sid: 'ServeTransform', actions: ['sagemaker:CreateModel', 'sagemaker:DeleteModel', 'sagemaker:CreateTransformJob',
          'sagemaker:DescribeTransformJob', 'sagemaker:StopTransformJob', 'sagemaker:AddTags'],
        resources: [`${sm}:model/ceap-${config.stage}-*`, `${sm}:transform-job/ceap-${config.stage}-*`] }),
        passFamilyRole(config),
        new iam.PolicyStatement({ sid: 'ServeFiles', actions: ['s3:GetObject', 's3:PutObject'],
          resources: [artifacts.arnForObjects('models/*'), artifacts.arnForObjects('sagemaker/*')] }),
        new iam.PolicyStatement({ sid: 'ServeOnlineItems', actions: ['dynamodb:BatchWriteItem', 'dynamodb:PutItem'], resources: [table],
          conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ONLINE_PREFIXES } } }),
      ],
    });
    policy.attachToRole(role);
    Validations.of(policy).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Transform models and jobs are named ceap-<stage>-*, family roles live under role/ceap/<stage>/sm/, files under two artifact prefixes, and online items under FEATURES#.' });
  }
}

/** servingCopyStatements read a training job's model archive and write its uncompressed serving copy. */
function servingCopyStatements(artifacts: s3.IBucket): iam.PolicyStatement[] {
  return [
    new iam.PolicyStatement({ sid: 'ReadModelArchives', actions: ['s3:GetObject'], resources: [artifacts.arnForObjects('sagemaker/*')] }),
    new iam.PolicyStatement({ sid: 'WriteServingCopies', actions: ['s3:PutObject', 's3:AbortMultipartUpload'], resources: [artifacts.arnForObjects('sagemaker/*/serving/*')] }),
  ];
}

function passFamilyRole(config: StageConfig): iam.PolicyStatement {
  return new iam.PolicyStatement({ sid: 'PassFamilyRole', actions: ['iam:PassRole'], resources: [`arn:aws:iam::${config.account}:role/ceap/${config.stage}/sm/*`],
    conditions: { StringEquals: { 'iam:PassedToService': 'sagemaker.amazonaws.com' } } });
}

/** endpointsStatements are what the endpoints Lambda may do: CEAP's endpoints, their configs, models, scaling and alarms. */
export function endpointsStatements(config: StageConfig): iam.PolicyStatement[] {
  const sm = `arn:aws:sagemaker:${config.region}:${config.account}`;
  const table = `arn:aws:dynamodb:${config.region}:${config.account}:table/${stateTableName(config)}`;
  const own = (kind: string) => `${sm}:${kind}/ceap-${config.stage}-*`;
  return [
    new iam.PolicyStatement({ sid: 'ReadRecipes', actions: ['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:Scan'], resources: [table] }),
    new iam.PolicyStatement({ sid: 'EndpointRecords', actions: ['dynamodb:PutItem'], resources: [table],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['RECIPE#*'] } } }),
    new iam.PolicyStatement({ sid: 'RepairReadCopies', actions: ['dynamodb:UpdateItem', 'dynamodb:DeleteItem'], resources: [table],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['MODEL#*'] } } }),
    new iam.PolicyStatement({ sid: 'Endpoints', actions: ['sagemaker:CreateModel', 'sagemaker:DeleteModel', 'sagemaker:DescribeModel',
      'sagemaker:CreateEndpointConfig', 'sagemaker:DeleteEndpointConfig', 'sagemaker:DescribeEndpointConfig', 'sagemaker:CreateEndpoint',
      'sagemaker:UpdateEndpoint', 'sagemaker:DeleteEndpoint', 'sagemaker:DescribeEndpoint', 'sagemaker:AddTags', 'sagemaker:ListTags',
      'sagemaker:UpdateEndpointWeightsAndCapacities'],
    resources: [own('model'), own('endpoint-config'), own('endpoint')] }),
    new iam.PolicyStatement({ sid: 'ReadTrainingJobs', actions: ['sagemaker:DescribeTrainingJob'], resources: [own('training-job')] }),
    new iam.PolicyStatement({ sid: 'ListSageMaker', actions: ['sagemaker:ListEndpoints', 'sagemaker:ListEndpointConfigs', 'sagemaker:ListModels'], resources: ['*'] }),
    passFamilyRole(config),
    new iam.PolicyStatement({ sid: 'Scaling', actions: ['application-autoscaling:RegisterScalableTarget', 'application-autoscaling:DeregisterScalableTarget',
      'application-autoscaling:PutScalingPolicy', 'application-autoscaling:DescribeScalableTargets', 'application-autoscaling:DescribeScalingPolicies',
      'cloudwatch:DescribeAlarms'], resources: ['*'] }),
    new iam.PolicyStatement({ sid: 'RollbackAlarms', actions: ['cloudwatch:PutMetricAlarm', 'cloudwatch:DeleteAlarms', 'cloudwatch:TagResource',
      'cloudwatch:ListTagsForResource'],
      resources: [`arn:aws:cloudwatch:${config.region}:${config.account}:alarm:ceap-${config.stage}-*`] }),
    new iam.PolicyStatement({ sid: 'ScalingAlarms', actions: ['cloudwatch:PutMetricAlarm', 'cloudwatch:DeleteAlarms'], resources: ['*'] }),
    new iam.PolicyStatement({ sid: 'ScalingRole', actions: ['iam:CreateServiceLinkedRole'], resources: ['*'],
      conditions: { StringEquals: { 'iam:AWSServiceName': 'sagemaker.application-autoscaling.amazonaws.com' } } }),
    new iam.PolicyStatement({ sid: 'Quotas', actions: ['servicequotas:ListServiceQuotas'], resources: ['*'] }),
    new iam.PolicyStatement({ sid: 'ReserveHours', actions: ['lambda:InvokeFunction'], resources: [gateArn(config)] }),
  ];
}
