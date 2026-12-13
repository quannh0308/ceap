import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as cloudwatch from 'aws-cdk-lib/aws-cloudwatch';
import * as actions from 'aws-cdk-lib/aws-cloudwatch-actions';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { SqsEventSource } from 'aws-cdk-lib/aws-lambda-event-sources';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sns from 'aws-cdk-lib/aws-sns';
import * as subs from 'aws-cdk-lib/aws-sns-subscriptions';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import { Construct } from 'constructs';
import { buildAppExecutorStatements } from './app-templates';
import { UPLOADS_PREFIX } from './ingest-jobs';
import { StageConfig } from './stage-config';

export const WORKER_TIMEOUT_MINUTES = 12;
export const WORK_VISIBILITY_MINUTES = 15;
export const WORK_MAX_RECEIVES = 3;
export const WORKER_CONCURRENCY = 2;

export interface WorkQueueProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  landing: s3.IBucket;
  code: lambda.Code;
  removalPolicy: RemovalPolicy;
}

export function workerName(config: StageConfig): string {
  return `ceap-${config.stage}-worker`;
}

export class WorkQueue extends Construct {
  readonly queue: sqs.Queue;
  readonly deadLetters: sqs.Queue;
  readonly worker: lambda.Function;
  readonly giveUp: lambda.Function;
  readonly alarm: cloudwatch.Alarm;

  constructor(scope: Construct, id: string, props: WorkQueueProps) {
    super(scope, id);
    const { config } = props;
    const name = `ceap-${config.stage}-work`;
    this.deadLetters = new sqs.Queue(this, 'DeadLetters', {
      queueName: `${name}-dlq`, retentionPeriod: Duration.days(14), visibilityTimeout: Duration.minutes(2), enforceSSL: true,
      encryption: sqs.QueueEncryption.KMS, encryptionMasterKey: props.key, removalPolicy: props.removalPolicy,
    });
    Validations.of(this.deadLetters).acknowledge({ id: 'AwsSolutions-SQS3', reason: 'This is the dead-letter queue of the work queue.' });
    this.queue = new sqs.Queue(this, 'Queue', {
      queueName: name, visibilityTimeout: Duration.minutes(WORK_VISIBILITY_MINUTES), enforceSSL: true,
      encryption: sqs.QueueEncryption.KMS, encryptionMasterKey: props.key, removalPolicy: props.removalPolicy,
      deadLetterQueue: { queue: this.deadLetters, maxReceiveCount: WORK_MAX_RECEIVES },
    });
    this.worker = this.createWorker(props, workerName(config), '', WORKER_TIMEOUT_MINUTES);
    this.worker.addEventSource(new SqsEventSource(this.queue, { batchSize: 1, reportBatchItemFailures: true, maxConcurrency: WORKER_CONCURRENCY }));
    this.giveUp = this.createWorker(props, `${workerName(config)}-dlq`, 'dead_letter', 1);
    this.giveUp.addEventSource(new SqsEventSource(this.deadLetters, { batchSize: 1, reportBatchItemFailures: true, maxConcurrency: WORKER_CONCURRENCY }));
    this.alarm = this.createAlarm(props);
  }

  private createWorker(props: WorkQueueProps, name: string, mode: string, minutes: number): lambda.Function {
    const logGroup = new logs.LogGroup(this, `${name}-logs`, {
      logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy,
    });
    const role = new iam.Role(this, `${name}-role`, { roleName: `${name}-${props.config.region}`, assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    buildWorkerStatements(props, logGroup).forEach((st) => role.addToPolicy(st));
    Validations.of(role).acknowledge({
      id: 'AwsSolutions-IAM5', reason: 'Wildcards cover the uploads/ prefix, the ceap-<stage>-app- functions and their signing keys, and connector items.',
    });
    const environment: Record<string, string> = {
      CEAP_STAGE: props.config.stage, CEAP_TABLE_NAME: props.table.tableName, CEAP_LANDING_BUCKET: props.landing.bucketName,
    };
    if (mode !== '') environment.CEAP_WORKER_MODE = mode;
    return new lambda.Function(this, name, {
      functionName: name, runtime: lambda.Runtime.PROVIDED_AL2023, architecture: lambda.Architecture.ARM_64, tracing: lambda.Tracing.ACTIVE, handler: 'bootstrap',
      code: props.code, memorySize: 256, timeout: Duration.minutes(minutes),
      role, logGroup, environment,
    });
  }

  private createAlarm(props: WorkQueueProps): cloudwatch.Alarm {
    const topic = new sns.Topic(this, 'Alarms', { topicName: `ceap-${props.config.stage}-work-alarms`, enforceSSL: true, masterKey: props.key });
    topic.addSubscription(new subs.EmailSubscription(props.config.alarmEmail));
    const alarm = new cloudwatch.Alarm(this, 'GaveUp', {
      alarmName: `ceap-${props.config.stage}-work-gave-up`,
      alarmDescription: 'A work item failed three times and moved to the dead-letter queue.',
      metric: this.deadLetters.metricNumberOfMessagesSent({ period: Duration.minutes(5), statistic: 'Sum' }),
      threshold: 1, evaluationPeriods: 1, comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD,
      treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
    });
    alarm.addAlarmAction(new actions.SnsAction(topic));
    return alarm;
  }
}

export function buildWorkerStatements(props: WorkQueueProps, logGroup: logs.ILogGroup): iam.PolicyStatement[] {
  const connectorKeys = { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['CONNECTOR#*', 'DATASET#*'] } };
  return [
    new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [logGroup.logGroupArn] }),
    new iam.PolicyStatement({
      actions: ['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem'],
      resources: [props.table.tableArn], conditions: connectorKeys,
    }),
    new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:Encrypt', 'kms:GenerateDataKey'], resources: [props.key.keyArn] }),
    new iam.PolicyStatement({ actions: ['s3:PutObject'], resources: [props.landing.arnForObjects(`${UPLOADS_PREFIX}*`)] }),
    ...buildAppExecutorStatements(props.config),
  ];
}

export function buildQueueSendStatement(queue: sqs.IQueue): iam.PolicyStatement {
  return new iam.PolicyStatement({ actions: ['sqs:SendMessage'], resources: [queue.queueArn] });
}
