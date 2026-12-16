import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { DATASET_READY } from './ingest-workflow';
import { StageConfig } from './stage-config';

export const QUIET_SECONDS = 900;
export const MONITOR_RUNS_PER_DAY = 2;
export const MONITOR_MONTHLY_CAP_USD = 5;

export interface MonitorGateProps {
  config: StageConfig;
  key: kms.IKey;
  bus: events.IEventBus;
  handler: lambda.IFunction;
  removalPolicy: RemovalPolicy;
}

export function monitorGateName(config: StageConfig): string {
  return `ceap-${config.stage}-monitor-gate`;
}

// The gate waits for a quiet time per family, so a load of several tables starts one monitor run; the API function checks the caps and starts the Glue job.
export class MonitorGate extends Construct {
  readonly stateMachine: sfn.StateMachine;
  readonly rule: events.Rule;

  constructor(scope: Construct, id: string, props: MonitorGateProps) {
    super(scope, id);
    const { config } = props;
    const logGroup = new logs.LogGroup(this, 'Logs', {
      logGroupName: `/aws/vendedlogs/states/${monitorGateName(config)}`,
      retention: logs.RetentionDays.ONE_MONTH,
      removalPolicy: props.removalPolicy,
    });
    const wait = sfn.Wait.jsonata(this, 'QuietTime', { time: sfn.WaitTime.duration(Duration.seconds(QUIET_SECONDS)) });
    const gate = tasks.LambdaInvoke.jsonata(this, 'CheckCapsAndStart', {
      lambdaFunction: props.handler,
      payload: sfn.TaskInput.fromObject({
        monitorGate: {
          dataset: '{% $states.input.detail.dataset %}',
          version: '{% $states.input.detail.version %}',
          readyAt: '{% $states.input.detail.readyAt %}',
        },
      }),
      taskTimeout: sfn.Timeout.duration(Duration.seconds(60)),
    });
    this.stateMachine = new sfn.StateMachine(this, 'StateMachine', {
      stateMachineName: monitorGateName(config),
      queryLanguage: sfn.QueryLanguage.JSONATA,
      definitionBody: sfn.DefinitionBody.fromChainable(wait.next(gate)),
      timeout: Duration.minutes(30),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ERROR, includeExecutionData: false },
    });
    props.key.grantEncryptDecrypt(this.stateMachine);
    Validations.of(this.stateMachine.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'CDK grants the API function invoke on its versions, KMS key actions on the stage key only, and X-Ray and log delivery need *.',
    });
    this.rule = new events.Rule(this, 'ReadyRule', {
      ruleName: `ceap-${config.stage}-dataset-ready`,
      eventBus: props.bus,
      eventPattern: { source: ['ceap'], detailType: [DATASET_READY] },
      targets: [new targets.SfnStateMachine(this.stateMachine, { retryAttempts: 2 })],
    });
  }
}
