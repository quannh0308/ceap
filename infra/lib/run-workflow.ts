import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { GAPS_TIMEOUT_MINUTES } from './ingest-jobs';
import { StageConfig } from './stage-config';

export const RUN_TIMEOUT_SECONDS = 2400;
export const CHOOSE_TIMEOUT_SECONDS = 240;
export const ARBITRATE_TIMEOUT_SECONDS = 240;
export const EXECUTE_TIMEOUT_SECONDS = 240;
export const EXECUTE_KINDS = ['auto_fill', 'ask', 'hold', 'fix', 'route'];
export const RUN_ERROR_CODES = [
  'bad_gap_output',
  'gap_sql_error',
  'too_many_gaps',
  'unknown_field',
  'proposals_missing',
  'estimate_failed',
  'write_failed',
];

const RUN_KEY = "{% {'pk': {'S': 'PROGRAM#' & $programId}, 'sk': {'S': 'RUN#' & $runId}} %}";
const NOW = '{% $states.context.State.EnteredTime %}';
const CAUSE_MESSAGE = [
  "($cause := $exists($states.input.Cause) ? $string($states.input.Cause) : '';",
  " $glue := $contains($cause, '\"ErrorMessage\"') ? $parse($cause).ErrorMessage : '';",
  " $lambda := $contains($cause, '\"errorMessage\"') ? $parse($cause).errorMessage : '';",
  " $glue ? $string($glue) : ($lambda ? $string($lambda) : ($states.input.Error & ($cause = '' ? '' : ': ' & $cause))))",
].join('');
export const ERROR_MESSAGE = `{% $substring(${CAUSE_MESSAGE}, 0, 1000) %}`;
export const ERROR_CODE = [
  "{% $states.input.Error in ['States.Timeout', 'Sandbox.Timedout'] ? 'timeout' : (",
  `$found := $match(${CAUSE_MESSAGE}, /(${RUN_ERROR_CODES.join('|')})/);`,
  " $count($found) > 0 ? $found[0].groups[0] : 'run_failed') %}",
].join('');

export interface RunWorkflowProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  bus: events.IEventBus;
  gapsJobName: string;
  arbiter: lambda.IFunction;
  executor: lambda.IFunction;
  removalPolicy: RemovalPolicy;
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
      timeout: Duration.seconds(RUN_TIMEOUT_SECONDS),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
    props.key.grantEncryptDecrypt(this.stateMachine);
    Validations.of(this.stateMachine.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'CDK grants KMS key actions with wildcards on the stage key only, X-Ray and log delivery need *, and the arbiter and executor invokes cover their versions.',
    });
  }

  private buildDefinition(props: RunWorkflowProps): sfn.IChainable {
    const failed = this.recordFailure(props);
    const catchInto = (task: sfn.TaskStateBase): sfn.TaskStateBase =>
      task.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    const complete = catchInto(this.updateRun(props, 'Complete', 'succeeded'));
    complete.next(catchInto(this.emitCompleted(props, 'EmitCompleted', "'succeeded'", 'null'))).next(new sfn.Succeed(this, 'Done'));
    const unknownMode = sfn.Pass.jsonata(this, 'UnknownMode', {
      outputs: { Error: 'UnknownMode', Cause: "{% 'mode ' & $mode & ' is not dry_run or live' %}" },
    });
    unknownMode.next(failed);
    const arbitrate = catchInto(this.invokeArbitrate(props));
    const execute = this.mapExecute(props);
    execute.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    arbitrate.next(execute);
    execute.next(complete);
    const byMode = sfn.Choice.jsonata(this, 'ByMode')
      .when(sfn.Condition.jsonata("{% $mode = 'dry_run' %}"), complete)
      .when(sfn.Condition.jsonata("{% $mode = 'live' %}"), arbitrate)
      .otherwise(unknownMode);
    return this.readRun()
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
        programVersion: `{% ${input}.programVersion %}`,
        datasetVersion: `{% ${input}.datasetVersion %}`,
        runDay: `{% ${input}.runDay %}`,
        mode: `{% ${input}.mode %}`,
      },
    });
  }

  private runGapJob(props: RunWorkflowProps): tasks.GlueStartJobRun {
    return tasks.GlueStartJobRun.jsonata(this, 'GapJob', {
      glueJobName: props.gapsJobName,
      integrationPattern: sfn.IntegrationPattern.RUN_JOB,
      taskTimeout: sfn.Timeout.duration(Duration.minutes(GAPS_TIMEOUT_MINUTES)),
      arguments: sfn.TaskInput.fromObject({
        '--run_id': '{% $runId %}',
        '--program': '{% $programId %}',
        '--version': '{% $string($programVersion) %}',
        '--dataset_version': '{% $string($datasetVersion) %}',
        '--run_day': '{% $runDay %}',
        '--mode': '{% $mode %}',
      }),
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

  private mapExecute(props: RunWorkflowProps): sfn.Map {
    const map = sfn.Map.jsonata(this, 'Execute', {
      items: sfn.ProvideItems.jsonArray(EXECUTE_KINDS),
      itemSelector: { runId: '{% $runId %}', kind: '{% $states.context.Map.Item.Value %}' },
      maxConcurrency: EXECUTE_KINDS.length,
    });
    map.itemProcessor(
      tasks.LambdaInvoke.jsonata(this, 'ExecuteKind', {
        lambdaFunction: props.executor,
        payload: sfn.TaskInput.fromObject({ runId: '{% $states.input.runId %}', kind: '{% $states.input.kind %}' }),
        taskTimeout: sfn.Timeout.duration(Duration.seconds(EXECUTE_TIMEOUT_SECONDS)),
        retryOnServiceExceptions: true,
      }),
    );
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

  private recordFailure(props: RunWorkflowProps): sfn.TaskStateBase {
    const extra = { errorCode: ERROR_CODE, errorMessage: ERROR_MESSAGE };
    const record = this.updateRun(props, 'RecordFailure', 'failed', extra, { errorCode: ERROR_CODE });
    record.next(this.emitCompleted(props, 'EmitFailed', "'failed'", '$errorCode')).next(
      sfn.Fail.jsonata(this, 'RunFailed', { error: 'RunFailed', cause: '{% $errorCode %}' }),
    );
    return record;
  }
}
