import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { SqsEventSource } from 'aws-cdk-lib/aws-lambda-event-sources';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export const AGENT_BUDGET_USD = '0.25';
export const ATTENTION_KINDS = ['RunFailed', 'ConnectionDisabled', 'InstallFailed', 'ConnectorStalled', 'ReadoutDropped', 'ModelDrifted'];

export interface OpsAgentProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  bus: events.IEventBus;
  runMachineArn: string;
  code: lambda.Code;
  environment: Record<string, string>;
  statements: iam.PolicyStatement[];
  removalPolicy: RemovalPolicy;
}

export function agentName(config: StageConfig): string {
  return `ceap-${config.stage}-agent`;
}

export class OpsAgent extends Construct {
  readonly queue: sqs.Queue;
  readonly deadLetters: sqs.Queue;
  readonly fn: lambda.Function;

  constructor(scope: Construct, id: string, props: OpsAgentProps) {
    super(scope, id);
    const name = agentName(props.config);
    const queueProps = { enforceSSL: true, encryption: sqs.QueueEncryption.SQS_MANAGED, removalPolicy: props.removalPolicy };
    this.deadLetters = new sqs.Queue(this, 'DeadLetters', { ...queueProps, queueName: `${name}-dlq`, retentionPeriod: Duration.days(14) });
    Validations.of(this.deadLetters).acknowledge({ id: 'AwsSolutions-SQS3', reason: 'This is the dead-letter queue of the agent queue.' });
    this.queue = new sqs.Queue(this, 'Queue', {
      ...queueProps, queueName: name, visibilityTimeout: Duration.minutes(6), deadLetterQueue: { queue: this.deadLetters, maxReceiveCount: 2 },
    });
    this.fn = this.createFunction(props, name);
    this.fn.addEventSource(new SqsEventSource(this.queue, { batchSize: 1, reportBatchItemFailures: true, maxConcurrency: 2 }));
    this.addRules(props);
  }

  private addRules(props: OpsAgentProps): void {
    const target = new targets.SqsQueue(this.queue);
    new events.Rule(this, 'RunFailed', {
      ruleName: `${agentName(props.config)}-run-failed`,
      eventPattern: { source: ['aws.states'], detailType: ['Step Functions Execution Status Change'], detail: { status: ['FAILED', 'TIMED_OUT', 'ABORTED'], stateMachineArn: [props.runMachineArn] } },
      targets: [target],
    });
    new events.Rule(this, 'Attention', {
      ruleName: `${agentName(props.config)}-attention`, eventBus: props.bus,
      eventPattern: { source: ['ceap'], detailType: ATTENTION_KINDS },
      targets: [target],
    });
  }

  private createFunction(props: OpsAgentProps, name: string): lambda.Function {
    const logGroup = new logs.LogGroup(this, 'Logs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    const role = new iam.Role(this, 'Role', { roleName: `${name}-${props.config.region}`, assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    buildAgentStatements(props, logGroup).forEach((st) => role.addToPolicy(st));
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Wildcards cover the stage lake tables the read tools query and the agent-owned item keys.' });
    return new lambda.Function(this, 'Function', {
      functionName: name, runtime: lambda.Runtime.PROVIDED_AL2023, architecture: lambda.Architecture.ARM_64, tracing: lambda.Tracing.ACTIVE,
      handler: 'bootstrap', code: props.code, memorySize: 512, timeout: Duration.minutes(3), role, logGroup,
      environment: { ...props.environment, CEAP_ROLE: 'agent', AGENT_BUDGET_USD: AGENT_BUDGET_USD },
    });
  }
}

export function buildAgentStatements(props: OpsAgentProps, logGroup: logs.ILogGroup): iam.PolicyStatement[] {
  const stage = props.config.stage;
  const ownKeys = { 'ForAllValues:StringEquals': { 'dynamodb:LeadingKeys': [`PROPOSAL#${stage}`, `AGENTBUDGET#${stage}`, `AUDIT#${stage}`] } };
  return [
    new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [logGroup.logGroupArn] }),
    new iam.PolicyStatement({ actions: ['dynamodb:GetItem', 'dynamodb:Query'], resources: [props.table.tableArn, `${props.table.tableArn}/index/*`] }),
    new iam.PolicyStatement({ actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem'], resources: [props.table.tableArn], conditions: ownKeys }),
    new iam.PolicyStatement({ actions: ['dynamodb:PutItem'], resources: [props.table.tableArn], conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['AUDITIDX#*'] } } }),
    new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:GenerateDataKey'], resources: [props.key.keyArn] }),
    ...props.statements,
  ];
}
