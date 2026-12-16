import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { anomalyJobName } from './anomaly-job';
import { GLUE_TIMEOUT_MINUTES, GLUE_WORKERS, checksJobName } from './ingest-jobs';
import { gateState, gatedArgs } from './gate-state';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { UNIT_ARG, readOwnerUnit } from './owner-unit';
import { StageConfig } from './stage-config';

const VERSION_KEY =
  "{% {'pk': {'S': 'DATASET#' & $id}, 'sk': {'S': 'VERSION#' & $formatNumber($version, '000000')}} %}";
const VERSION_RECORD = { pk: "'DATASET#' & $id", sk: "'VERSION#' & $formatNumber($version, '000000')" };

export const CHECKS_QUEUE_RETRY: sfn.RetryProps = {
  errors: ['Glue.ConcurrentRunsExceededException'],
  interval: Duration.minutes(1),
  backoffRate: 1.5,
  maxAttempts: 20,
  maxDelay: Duration.minutes(10),
  jitterStrategy: sfn.JitterType.FULL,
};

export function checksMachineName(config: StageConfig): string {
  return `ceap-${config.stage}-checks`;
}

export function checksMachineArn(config: StageConfig): string {
  return `arn:aws:states:${config.region}:${config.account}:stateMachine:${checksMachineName(config)}`;
}

/** skippedReason is why a step did not run; a budget refusal gives the gate's own sentence. */
export function skippedReason(step: string): string {
  return [
    "{% ($cause := $exists($states.input.Cause) ? $string($states.input.Cause) : '';",
    " $refused := $states.input.Error = 'BudgetRefused' and $contains($cause, '\"errorMessage\"');",
    ` $substring($refused ? $string($parse($cause).errorMessage) : '${step} did not run: ' & $states.input.Error & ($cause = '' ? '' : ': ' & $cause), 0, 500)) %}`,
  ].join('');
}

/** recordChecksSkipped writes why a checks or anomaly job did not run on the version item, then goes on. */
export function recordChecksSkipped(scope: Construct, id: string, table: dynamodb.ITableV2, step: string): tasks.CallAwsService {
  return tasks.CallAwsService.jsonata(scope, id, {
    service: 'dynamodb',
    action: 'updateItem',
    iamResources: [table.tableArn],
    iamAction: 'dynamodb:UpdateItem',
    parameters: {
      TableName: table.tableName,
      Key: VERSION_KEY,
      UpdateExpression: 'SET checksSkipped = :r',
      ConditionExpression: 'attribute_exists(pk)',
      ExpressionAttributeValues: { ':r': { S: skippedReason(step) } },
    },
    outputs: '{% $states.input %}',
  });
}

export interface ChecksWorkflowProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  removalPolicy: RemovalPolicy;
  gate: lambda.IFunction;
}

/** ChecksWorkflow runs the checks and anomaly jobs on one version, waiting while Glue is busy, so a confirm never loses its checks. */
export class ChecksWorkflow extends Construct {
  readonly stateMachine: sfn.StateMachine;

  constructor(scope: Construct, id: string, props: ChecksWorkflowProps) {
    super(scope, id);
    const logGroup = new logs.LogGroup(this, 'Logs', {
      logGroupName: `/aws/vendedlogs/states/${checksMachineName(props.config)}`,
      retention: logs.RetentionDays.ONE_MONTH,
      removalPolicy: props.removalPolicy,
    });
    this.stateMachine = new sfn.StateMachine(this, 'StateMachine', {
      stateMachineName: checksMachineName(props.config),
      queryLanguage: sfn.QueryLanguage.JSONATA,
      definitionBody: sfn.DefinitionBody.fromChainable(this.buildDefinition(props)),
      timeout: Duration.hours(4),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
    props.key.grantEncryptDecrypt(this.stateMachine);
    Validations.of(this.stateMachine.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'CDK grants KMS key actions with wildcards on the stage key only, and X-Ray and log delivery need *.',
    });
  }

  private buildDefinition(props: ChecksWorkflowProps): sfn.IChainable {
    const done = new sfn.Succeed(this, 'Done');
    const anomaly = this.runJob(props, anomalyJobName(props.config), 'RunAnomaly', 'RecordAnomalySkipped', 'the anomaly check', done);
    const checks = this.runJob(props, checksJobName(props.config), 'RunChecks', 'RecordChecksSkipped', 'the checks', anomaly);
    const clear = tasks.CallAwsService.jsonata(this, 'ClearSkipped', {
      service: 'dynamodb',
      action: 'updateItem',
      iamResources: [props.table.tableArn],
      iamAction: 'dynamodb:UpdateItem',
      parameters: { TableName: props.table.tableName, Key: VERSION_KEY, UpdateExpression: 'REMOVE checksSkipped', ConditionExpression: 'attribute_exists(pk)' },
    });
    const start = sfn.Pass.jsonata(this, 'ReadInput', { assign: { id: '{% $states.input.id %}', version: '{% $number($states.input.version) %}' } });
    return start
      .next(readOwnerUnit(this, 'ReadOwnerUnit', props.table.tableName, props.table.tableArn, "'DATASET#' & $id"))
      .next(clear)
      .next(checks);
  }

  private runJob(props: ChecksWorkflowProps, job: string, id: string, skippedId: string, step: string, next: sfn.IChainable): sfn.TaskStateBase {
    const cost = id.replace(/^Run/, '').toLowerCase();
    const run = tasks.GlueStartJobRun.jsonata(this, id, {
      glueJobName: job,
      integrationPattern: sfn.IntegrationPattern.RUN_JOB,
      workerConfiguration: { workerTypeV2: tasks.WorkerTypeV2.G_1X, numberOfWorkers: GLUE_WORKERS },
      taskTimeout: sfn.Timeout.duration(Duration.minutes(GLUE_TIMEOUT_MINUTES)),
      arguments: sfn.TaskInput.fromObject({ '--dataset_id': '{% $id %}', '--dataset_version': '{% $string($version) %}', '--unit': UNIT_ARG, ...gatedArgs(cost, VERSION_RECORD) }),
    });
    run.addRetry(CHECKS_QUEUE_RETRY);
    const skipped = recordChecksSkipped(this, skippedId, props.table, step);
    skipped.next(next);
    run.addCatch(skipped, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    run.next(next);
    const gate = gateState(this, id.replace(/^Run/, ''), props.gate, { step: cost, job, workers: GLUE_WORKERS, timeoutMinutes: GLUE_TIMEOUT_MINUTES, record: VERSION_RECORD });
    gate.addCatch(skipped, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    gate.next(run);
    return gate;
  }
}
