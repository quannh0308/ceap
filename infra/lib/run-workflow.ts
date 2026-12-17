import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { ROOT_UNIT, UNIT_ARG } from './owner-unit';
import { grantGlueRuns, sizedRun, tableMinutes } from './glue-run';
import { StageConfig } from './stage-config';
import { gateState, gatedArgs } from './gate-state';

export const RUN_TIMEOUT_SECONDS = 3600;
export const CHOOSE_TIMEOUT_SECONDS = 240;
export const ARBITRATE_TIMEOUT_SECONDS = 240;
export const EXECUTE_TIMEOUT_SECONDS = 240;
export const BATCH_ATTEMPTS = 3;
export const MIN_GLUE_WORKERS = 2;
export const RUN_ERROR_CODES = [
  'bad_gap_output',
  'gap_sql_error',
  'too_many_gaps',
  'unknown_field',
  'proposals_missing',
  'estimate_failed',
  'write_failed',
  'budget_refused',
];

const RUN_KEY = "{% {'pk': {'S': 'PROGRAM#' & $programId}, 'sk': {'S': 'RUN#' & $runId}} %}";
const RUN_RECORD = { pk: "'PROGRAM#' & $programId", sk: "'RUN#' & $runId" };
const NOW = '{% $states.context.State.EnteredTime %}';
const CAUSE_MESSAGE = [
  "($cause := $exists($states.input.Cause) ? $string($states.input.Cause) : '';",
  " $glue := $contains($cause, '\"ErrorMessage\"') ? $parse($cause).ErrorMessage : '';",
  " $lambda := $contains($cause, '\"errorMessage\"') ? $parse($cause).errorMessage : '';",
  " $glue ? $string($glue) : ($lambda ? $string($lambda) : ($states.input.Error & ($cause = '' ? '' : ': ' & $cause))))",
].join('');
export const ERROR_MESSAGE = `{% $substring(${CAUSE_MESSAGE}, 0, 1000) %}`;
export const FAILED_BATCHES = "{% $string($states.input.failedBatches) & ' of ' & $string($states.input.batches) & ' action batches failed after 3 tries' %}";
export const ERROR_CODE = [
  "{% $states.input.Error in ['States.Timeout', 'Sandbox.Timedout'] ? 'timeout' : ($states.input.Error = 'BudgetRefused' ? 'budget_refused' : (",
  `$found := $match(${CAUSE_MESSAGE}, /(${RUN_ERROR_CODES.join('|')})/);`,
  " $count($found) > 0 ? $found[0].groups[0] : 'run_failed')) %}",
].join('');

export interface RunWorkflowProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  bus: events.IEventBus;
  gapsJobName: string;
  arbiter: lambda.IFunction;
  executor: lambda.IFunction;
  artifacts: s3.IBucket;
  apiFunctionArn: string;
  removalPolicy: RemovalPolicy;
  gate: lambda.IFunction;
}

export function glueWorkersExpression(config: StageConfig): string {
  const { maxWorkers, rowsPerWorker } = config.glue;
  return `{% $max([${MIN_GLUE_WORKERS}, $min([${Math.max(maxWorkers, MIN_GLUE_WORKERS)}, $ceil($datasetRows / ${rowsPerWorker})])]) %}`;
}

export class RunWorkflow extends Construct {
  readonly stateMachine: sfn.StateMachine;

  constructor(scope: Construct, id: string, props: RunWorkflowProps) {
    super(scope, id);
    const { config } = props;
    const logGroup = new logs.LogGroup(this, 'Logs', {
      logGroupName: `/aws/vendedlogs/states/ceap-${config.stage}-run`,
      retention: logs.RetentionDays.ONE_MONTH,
      removalPolicy: props.removalPolicy,
    });
    this.stateMachine = new sfn.StateMachine(this, 'StateMachine', {
      stateMachineName: `ceap-${config.stage}-run`,
      queryLanguage: sfn.QueryLanguage.JSONATA,
      definitionBody: sfn.DefinitionBody.fromChainable(this.buildDefinition(props)),
      timeout: Duration.hours(Math.max(config.ingest.maxHours, RUN_TIMEOUT_SECONDS / 3600)),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
    props.key.grantEncryptDecrypt(this.stateMachine);
    grantGlueRuns(this.stateMachine.role, config, [props.gapsJobName]);
    Validations.of(this.stateMachine.node.findChild('DistributedMapPolicy')).acknowledge({
      id: 'AwsSolutions-IAM5', reason: 'The distributed map starts and stops child executions of this state machine only.',
    });
    Validations.of(this.stateMachine.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'CDK grants KMS key actions with wildcards on the stage key only, X-Ray and log delivery need *, and the arbiter and executor invokes cover their versions.',
    });
  }

  private buildDefinition(props: RunWorkflowProps): sfn.IChainable {
    const failed = this.recordFailure(props);
    const catchInto = <T extends sfn.TaskStateBase | sfn.CustomState>(task: T): T =>
      task.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' }) as T;
    const complete = catchInto(this.updateRun(props, 'Complete', 'succeeded'));
    const done = new sfn.Succeed(this, 'Done');
    const refresh = this.refreshHome(props, done);
    complete.next(catchInto(this.emitCompleted(props, 'EmitCompleted', "'succeeded'", 'null'))).next(refresh);
    const partial = catchInto(this.updateRun(props, 'Partial', 'partially_succeeded', { errorCode: "{% 'failed_batches' %}", errorMessage: FAILED_BATCHES }));
    partial.next(catchInto(this.emitCompleted(props, 'EmitPartial', "'partially_succeeded'", "'failed_batches'"))).next(refresh);
    const tally = sfn.Choice.jsonata(this, 'AnyBatchFailed')
      .when(sfn.Condition.jsonata('{% $states.input.failedBatches > 0 %}'), partial)
      .otherwise(complete);
    const unknownMode = sfn.Pass.jsonata(this, 'UnknownMode', {
      outputs: { Error: 'UnknownMode', Cause: "{% 'mode ' & $mode & ' is not dry_run or live' %}" },
    });
    unknownMode.next(failed);
    const arbitrate = catchInto(this.invokeArbitrate(props));
    const execute = this.mapExecute(props);
    execute.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    arbitrate.next(execute);
    execute.next(tally);
    const byMode = sfn.Choice.jsonata(this, 'ByMode')
      .when(sfn.Condition.jsonata("{% $mode = 'dry_run' %}"), complete)
      .when(sfn.Condition.jsonata("{% $mode = 'live' %}"), arbitrate)
      .otherwise(unknownMode);
    return this.readRun()
      .next(catchInto(gateState(this, 'Gaps', props.gate, { step: 'gaps', job: props.gapsJobName, workers: glueWorkersExpression(props.config), timeoutMinutes: `{% ${tableMinutes(props.config, '$datasetRows')} %}`, record: RUN_RECORD })))
      .next(catchInto(this.runGapJob(props)))
      .next(catchInto(this.invokeChoose(props)))
      .next(byMode);
  }

  private readRun(): sfn.Pass {
    const input = '$states.input';
    return sfn.Pass.jsonata(this, 'ReadRun', {
      assign: {
        runId: `{% ${input}.runId %}`,
        programId: `{% ${input}.programId %}`,
        unit: `{% $exists(${input}.unit) ? ${input}.unit : '${ROOT_UNIT}' %}`,
        programVersion: `{% ${input}.programVersion %}`,
        datasetVersion: `{% ${input}.datasetVersion %}`,
        datasetRows: `{% $exists(${input}.datasetRows) ? ${input}.datasetRows : 0 %}`,
        runDay: `{% ${input}.runDay %}`,
        mode: `{% ${input}.mode %}`,
        joins: `{% $exists(${input}.joins) ? ${input}.joins : [] %}`,
      },
    });
  }

  private runGapJob(props: RunWorkflowProps): sfn.CustomState {
    const workers = glueWorkersExpression(props.config).replace(/^\{% /, '').replace(/ %\}$/, '');
    return sizedRun(this, 'GapJob', {
      job: props.gapsJobName,
      workers,
      minutes: tableMinutes(props.config, '$datasetRows'),
      args: {
        '--run_id': '{% $runId %}',
        '--program': '{% $programId %}',
        '--version': '{% $string($programVersion) %}',
        '--dataset_version': '{% $string($datasetVersion) %}',
        '--run_day': '{% $runDay %}',
        '--mode': '{% $mode %}',
        '--joins': '{% $string($joins) %}',
        '--unit': UNIT_ARG,
        ...gatedArgs('gaps', RUN_RECORD),
      },
      assign: {
        glue: '{% {"executionTime": $states.result.ExecutionTime, "workers": $states.result.NumberOfWorkers, "dpuSeconds": $states.result.DPUSeconds} %}',
      },
    });
  }

  private invokeChoose(props: RunWorkflowProps): tasks.LambdaInvoke {
    return tasks.LambdaInvoke.jsonata(this, 'Choose', {
      lambdaFunction: props.arbiter,
      payload: sfn.TaskInput.fromObject({ runId: '{% $runId %}', mode: '{% $mode %}', glue: '{% $glue %}' }),
      taskTimeout: sfn.Timeout.duration(Duration.seconds(CHOOSE_TIMEOUT_SECONDS)),
    });
  }

  private invokeArbitrate(props: RunWorkflowProps): tasks.LambdaInvoke {
    return tasks.LambdaInvoke.jsonata(this, 'Arbitrate', {
      lambdaFunction: props.arbiter,
      payload: sfn.TaskInput.fromObject({ runId: '{% $runId %}', mode: '{% $mode %}', step: 'arbitrate' }),
      taskTimeout: sfn.Timeout.duration(Duration.seconds(ARBITRATE_TIMEOUT_SECONDS)),
    });
  }

  private mapExecute(props: RunWorkflowProps): sfn.DistributedMap {
    const map = sfn.DistributedMap.jsonata(this, 'Execute', {
      itemReader: new sfn.S3JsonItemReader({ bucket: props.artifacts, key: "{% 'runs/' & $runId & '/batches/manifest.json' %}" }),
      itemSelector: { runId: '{% $runId %}', kind: '{% $states.context.Map.Item.Value.kind %}', batch: '{% $states.context.Map.Item.Value.key %}' },
      maxConcurrency: props.config.run.maxBatchConcurrency,
      mapExecutionType: sfn.StateMachineType.STANDARD,
      outputs: '{% {"batches": $count($states.result), "failedBatches": $count($states.result[failed])} %}',
    });
    const execute = tasks.LambdaInvoke.jsonata(this, 'ExecuteBatch', {
      lambdaFunction: props.executor,
      payload: sfn.TaskInput.fromObject({ runId: '{% $states.input.runId %}', kind: '{% $states.input.kind %}', batch: '{% $states.input.batch %}' }),
      taskTimeout: sfn.Timeout.duration(Duration.seconds(EXECUTE_TIMEOUT_SECONDS)),
      retryOnServiceExceptions: false,
      outputs: { failed: false },
    });
    execute.addRetry({ errors: [sfn.Errors.ALL], maxAttempts: BATCH_ATTEMPTS - 1, interval: Duration.seconds(2), backoffRate: 2, jitterStrategy: sfn.JitterType.FULL });
    execute.addCatch(sfn.Pass.jsonata(this, 'BatchFailed', { outputs: { failed: true, error: '{% $states.input.Error %}' } }), { errors: [sfn.Errors.ALL] });
    map.itemProcessor(execute);
    return map;
  }

  private updateRun(
    props: RunWorkflowProps,
    id: string,
    status: string,
    extra: Record<string, string> = {},
    assign?: Record<string, string>,
  ): tasks.CallAwsService {
    const values: Record<string, unknown> = { ':s': { S: status }, ':t': { S: NOW } };
    let update = 'SET #s = :s, finishedAt = :t';
    for (const [name, value] of Object.entries(extra)) {
      values[`:${name}`] = { S: value };
      update += `, ${name} = :${name}`;
    }
    return tasks.CallAwsService.jsonata(this, id, {
      service: 'dynamodb',
      action: 'updateItem',
      iamResources: [props.table.tableArn],
      iamAction: 'dynamodb:UpdateItem',
      parameters: {
        TableName: props.table.tableName,
        Key: RUN_KEY,
        UpdateExpression: update,
        ConditionExpression: 'attribute_exists(sk)',
        ExpressionAttributeNames: { '#s': 'status' },
        ExpressionAttributeValues: values,
      },
      assign,
    });
  }

  private emitCompleted(props: RunWorkflowProps, id: string, status: string, code: string): tasks.EventBridgePutEvents {
    return tasks.EventBridgePutEvents.jsonata(this, id, {
      entries: [
        {
          eventBus: props.bus,
          source: 'ceap',
          detailType: 'RunCompleted',
          detail: sfn.TaskInput.fromObject({
            runId: '{% $runId %}',
            programId: '{% $programId %}',
            programVersion: '{% $programVersion %}',
            mode: '{% $mode %}',
            runDay: '{% $runDay %}',
            status: `{% ${status} %}`,
            errorCode: `{% ${code} %}`,
          }),
        },
      ],
    });
  }

  private refreshHome(props: RunWorkflowProps, next: sfn.IChainable): sfn.TaskStateBase {
    const refresh = tasks.CallAwsService.jsonata(this, 'RefreshHome', {
      service: 'lambda',
      action: 'invoke',
      iamResources: [props.apiFunctionArn],
      iamAction: 'lambda:InvokeFunction',
      parameters: { FunctionName: props.apiFunctionArn, InvocationType: 'Event', Payload: "{% $string({'refreshProgram': $programId}) %}" },
    });
    refresh.addCatch(next, { errors: [sfn.Errors.ALL], outputs: '{% $states.input %}' });
    refresh.next(next);
    return refresh;
  }

  private recordFailure(props: RunWorkflowProps): sfn.TaskStateBase {
    const extra = { errorCode: ERROR_CODE, errorMessage: ERROR_MESSAGE };
    const record = this.updateRun(props, 'RecordFailure', 'failed', extra, { errorCode: ERROR_CODE });
    record.next(this.emitCompleted(props, 'EmitFailed', "'failed'", '$errorCode')).next(
      sfn.Fail.jsonata(this, 'RunFailed', { error: 'RunFailed', cause: '{% $errorCode %}' }),
    );
    return record;
  }
}
