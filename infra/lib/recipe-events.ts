import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { SqsEventSource } from 'aws-cdk-lib/aws-lambda-event-sources';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import { Construct } from 'constructs';
import { stateTableName } from './ingest-jobs';
import { RECIPE_METRICS, armSecretArn, recipeMachineArn } from './recipe-states';
import { StageConfig } from './stage-config';

export const RECIPE_EVENTS_TIMEOUT_SECONDS = 30;
export const RECIPE_EVENTS_MEMORY_MB = 512;
export const RECIPE_EVENTS_CONCURRENCY = 2;

export function recipeEventsName(config: StageConfig): string {
  return `ceap-${config.stage}-recipe-events`;
}

export function recipeEventsArn(config: StageConfig): string {
  return `arn:aws:lambda:${config.region}:${config.account}:function:${recipeEventsName(config)}`;
}

export interface RecipeEventsProps {
  config: StageConfig;
  key: kms.IKey;
  artifacts: s3.IBucket;
  code: lambda.Code;
  removalPolicy: RemovalPolicy;
}

// RecipeEvents is the reactive lane: one function the API calls for each event, fed also by a queue.
export class RecipeEvents extends Construct {
  readonly fn: lambda.Function;
  readonly queue: sqs.Queue;
  readonly deadLetters: sqs.Queue;

  constructor(scope: Construct, id: string, props: RecipeEventsProps) {
    super(scope, id);
    const { config } = props;
    const name = recipeEventsName(config);
    const queueProps = { enforceSSL: true, encryption: sqs.QueueEncryption.SQS_MANAGED, removalPolicy: props.removalPolicy };
    this.deadLetters = new sqs.Queue(this, 'DeadLetters', { ...queueProps, queueName: `${name}-dlq`, retentionPeriod: Duration.days(14) });
    Validations.of(this.deadLetters).acknowledge({ id: 'AwsSolutions-SQS3', reason: 'This is the dead-letter queue of the recipe events queue.' });
    this.queue = new sqs.Queue(this, 'Queue', {
      ...queueProps, queueName: name, visibilityTimeout: Duration.seconds(RECIPE_EVENTS_TIMEOUT_SECONDS * 6), deadLetterQueue: { queue: this.deadLetters, maxReceiveCount: 3 },
    });
    this.fn = this.createFunction(props, name);
    this.fn.addEventSource(new SqsEventSource(this.queue, { batchSize: 10, reportBatchItemFailures: true, maxConcurrency: RECIPE_EVENTS_CONCURRENCY }));
    this.fn.addToRolePolicy(new iam.PolicyStatement({ sid: 'InvokeRecipeEndpoints', actions: ['sagemaker:InvokeEndpoint'],
      resources: [`arn:aws:sagemaker:${props.config.region}:${props.config.account}:endpoint/ceap-${props.config.stage}-*`] }));
  }

  private createFunction(props: RecipeEventsProps, name: string): lambda.Function {
    const { config } = props;
    const logGroup = new logs.LogGroup(this, 'Logs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    const role = new iam.Role(this, 'Role', { roleName: name, assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    const table = `arn:aws:dynamodb:${config.region}:${config.account}:table/${stateTableName(config)}`;
    role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [`${logGroup.logGroupArn}:*`] }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:BatchGetItem'], resources: [table] }));
    role.addToPolicy(new iam.PolicyStatement({
      sid: 'EventDedup', actions: ['dynamodb:PutItem', 'dynamodb:DeleteItem'], resources: [table],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['EVENT#*'] } },
    }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [props.artifacts.arnForObjects('models/*')] }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['s3:PutObject'], resources: [props.artifacts.arnForObjects('executions/ev-*')] }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['states:StartExecution'], resources: [recipeMachineArn(config, 'score')] }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['cloudwatch:PutMetricData'], resources: ['*'], conditions: { StringEquals: { 'cloudwatch:namespace': RECIPE_METRICS } } }));
    role.addToPolicy(new iam.PolicyStatement({ sid: 'DenyArmSecrets', effect: iam.Effect.DENY, actions: ['secretsmanager:*'], resources: [armSecretArn(config)] }));
    props.key.grantEncryptDecrypt(role);
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Models and event run outputs are prefixes of the artifacts bucket, dedup items are EVENT# keys, metric data is scoped by namespace, and X-Ray needs *.' });
    return new lambda.Function(this, 'Function', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      handler: 'bootstrap',
      code: props.code,
      role,
      memorySize: RECIPE_EVENTS_MEMORY_MB,
      timeout: Duration.seconds(RECIPE_EVENTS_TIMEOUT_SECONDS),
      logGroup,
      tracing: lambda.Tracing.ACTIVE,
      environment: {
        CEAP_STAGE: config.stage, CEAP_TABLE_NAME: stateTableName(config), CEAP_ARTIFACTS_BUCKET: props.artifacts.bucketName,
        CEAP_RECIPE_SCORE_MACHINE: recipeMachineArn(config, 'score'),
      },
    });
  }
}
