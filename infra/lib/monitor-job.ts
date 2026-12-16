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
export const MODEL_CHECKED = 'ModelChecked';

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
  readonly checkedRule: events.Rule;

  constructor(scope: Construct, id: string, props: MonitorGateProps) {
    super(scope, id);
    const { config } = props;
    const logGroup = new logs.LogGroup(this, 'Logs', {
      logGroupName: `/aws/vendedlogs/states/${monitorGateName(config)}`,
      retention: logs.RetentionDays.ONE_MONTH,
      removalPolicy: props.removalPolicy,
    });
    const call = (stepId: string, phase: string): tasks.LambdaInvoke =>
      tasks.LambdaInvoke.jsonata(this, stepId, {
        lambdaFunction: props.handler,
        payload: sfn.TaskInput.fromObject({
          monitorGate: { dataset: '{% $ready.dataset %}', version: '{% $ready.version %}', readyAt: '{% $ready.readyAt %}', phase },
        }),
        taskTimeout: sfn.Timeout.duration(Duration.seconds(60)),
      });
    const mark = call('MarkReady', 'mark');
    const read = sfn.Pass.jsonata(this, 'ReadEvent', { assign: { ready: '{% $states.input.detail %}' } });
    const wait = sfn.Wait.jsonata(this, 'QuietTime', { time: sfn.WaitTime.duration(Duration.seconds(QUIET_SECONDS)) });
    const gate = call('CheckCapsAndStart', 'start');
    this.stateMachine = new sfn.StateMachine(this, 'StateMachine', {
      stateMachineName: monitorGateName(config),
      queryLanguage: sfn.QueryLanguage.JSONATA,
      definitionBody: sfn.DefinitionBody.fromChainable(read.next(mark).next(wait).next(gate)),
      timeout: Duration.minutes(30),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
    props.key.grantEncryptDecrypt(this.stateMachine);
    Validations.of(this.stateMachine.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'CDK grants the API function invoke on its versions, KMS key actions on the stage key only, and X-Ray and log delivery need *.',
    });
    this.rule = buildReadyRule(this, props, this.stateMachine);
    this.checkedRule = buildCheckedRule(this, props);
  }
}

// After each health record the API function runs the automatic rungs and the roll back check.
function buildCheckedRule(scope: Construct, props: MonitorGateProps): events.Rule {
  return new events.Rule(scope, 'CheckedRule', {
    ruleName: `ceap-${props.config.stage}-model-checked`,
    eventBus: props.bus,
    eventPattern: { source: ['ceap'], detailType: [MODEL_CHECKED] },
    targets: [
      new targets.LambdaFunction(props.handler, {
        retryAttempts: 2,
        event: events.RuleTargetInput.fromObject({
          remedyCheck: { ref: events.EventField.fromPath('$.detail.ref'), dataVersion: events.EventField.fromPath('$.detail.dataVersion') },
        }),
      }),
    ],
  });
}

function buildReadyRule(scope: Construct, props: MonitorGateProps, machine: sfn.StateMachine): events.Rule {
  return new events.Rule(scope, 'ReadyRule', {
    ruleName: `ceap-${props.config.stage}-dataset-ready`,
    eventBus: props.bus,
    eventPattern: { source: ['ceap'], detailType: [DATASET_READY] },
    targets: [new targets.SfnStateMachine(machine, { retryAttempts: 2 })],
  });
}
