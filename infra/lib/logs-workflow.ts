import { Duration, RemovalPolicy, Size, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import { Construct } from 'constructs';
import { glueRates, ingestMachineArn } from './import-workflow';
import { IMPORTS_PREFIX, LOGSTATE_PREFIX, LOGWORK_PREFIX, ingestRoleName, logsJobName, logworkName } from './ingest-jobs';
import { gateJson, gatedArgs, settleJson } from './gate-state';
import { grantGlueRuns, MIN_RUN_MINUTES, STATE_SLACK_SECONDS } from './glue-run';
import { ROOT_UNIT } from './owner-unit';
import { StageConfig } from './stage-config';

type State = Record<string, unknown>;

const COPY_BATCH = 20;
const SECOND_PASS_LINES = 500_000;
const UNPACK_USD = '{% 0.05 %}';
const VERSION_KEY = "{'pk': {'S': 'DATASET#' & $id}, 'sk': {'S': 'VERSION#000001'}}";
const OWNER_KEY = "{'pk': {'S': 'DATASET#' & $id}, 'sk': {'S': 'OWNER'}}";
const RECORD = { pk: "'DATASET#' & $id", sk: "'VERSION#000001'" };
const PLAN = "'imports/' & $id & '/' & $string($run) & '/_plan/'";
const NOW = '{% $states.context.State.EnteredTime %}';
const STAGING = (landing: string) => `'s3://${landing}/logwork/' & $id & '/' & $string($run) & '/'`;
const RUN_FAILURE_REASON = [
  "{% ($cause := $exists($states.input.Cause) ? $string($states.input.Cause) : '';",
  " $msg := $contains($cause, '\"errorMessage\"') ? $string($parse($cause).errorMessage) : (($exists($states.input.Error) ? $string($states.input.Error) : 'unknown') & ($cause = '' ? '' : ': ' & $cause));",
  " $substring('log run ' & $string($run) & ' failed: ' & $msg, 0, 1000)) %}",
].join('');
const failTo = (next: string) => [{ ErrorEquals: ['States.ALL'], Next: next, Output: '{% $states.errorOutput %}' }];
const LAMBDA_RETRY = [{ ErrorEquals: ['Lambda.TooManyRequestsException', 'Lambda.ServiceException', 'Lambda.SdkClientException'], IntervalSeconds: 5, BackoffRate: 2, MaxAttempts: 3 }];

export function logrunMachineName(config: StageConfig): string {
  return `ceap-${config.stage}-logrun`;
}

export function logrunMachineArn(config: StageConfig): string {
  return `arn:aws:states:${config.region}:${config.account}:stateMachine:${logrunMachineName(config)}`;
}

export interface LogsWorkflowProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  landing: s3.IBucket;
  copierCode: lambda.Code;
  copier: lambda.IFunction;
  gate: lambda.IFunction;
  removalPolicy: RemovalPolicy;
}

/**
 * LogsWorkflow is one log run: list the new files as the copier, copy them server side, unpack archives as the ingest
 * role, run the log job, an optional second mining pass, the append ingest of the run, then commit the ledger.
 */
export class LogsWorkflow extends Construct {
  readonly logwork: lambda.Function;
  readonly stateMachine: sfn.StateMachine;

  constructor(scope: Construct, id: string, props: LogsWorkflowProps) {
    super(scope, id);
    const { config } = props;
    this.logwork = this.createLogwork(props);
    const logGroup = new logs.LogGroup(this, 'Logs', {
      logGroupName: `/aws/vendedlogs/states/${logrunMachineName(config)}`,
      retention: logs.RetentionDays.ONE_MONTH,
      removalPolicy: props.removalPolicy,
    });
    const fns = { copier: props.copier.functionArn, logwork: this.logwork.functionArn, gate: props.gate.functionArn };
    this.stateMachine = new sfn.StateMachine(this, 'StateMachine', {
      stateMachineName: logrunMachineName(config),
      definitionBody: sfn.DefinitionBody.fromString(JSON.stringify(buildLogsDefinition(config, props, fns))),
      timeout: Duration.hours(config.ingest.maxHours * 2),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
    this.grantMachine(props);
  }

  // createLogwork runs the unpack and commit steps as the ingest role, the only role that reads landed lines.
  private createLogwork(props: LogsWorkflowProps): lambda.Function {
    const { config } = props;
    const name = logworkName(config);
    const logGroup = new logs.LogGroup(this, 'LogworkLogs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    return new lambda.Function(this, 'Logwork', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      handler: 'bootstrap',
      code: props.copierCode,
      role: iam.Role.fromRoleName(this, 'IngestRole', ingestRoleName(config), { mutable: false }),
      memorySize: 3008,
      ephemeralStorageSize: Size.gibibytes(10),
      timeout: Duration.seconds(900),
      logGroup,
      tracing: lambda.Tracing.ACTIVE,
      environment: { ...logsEnvironment(config, props), CEAP_GLUE_RATES: glueRates(config) },
    });
  }

  private grantMachine(props: LogsWorkflowProps): void {
    const { config } = props;
    const role = this.stateMachine.role;
    [props.copier, this.logwork, props.gate].forEach((fn) => fn.grantInvoke(role));
    grantGlueRuns(role, config, [logsJobName(config)]);
    role.addToPrincipalPolicy(new iam.PolicyStatement({ actions: ['dynamodb:UpdateItem', 'dynamodb:GetItem'], resources: [props.table.tableArn] }));
    role.addToPrincipalPolicy(new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [props.landing.arnForObjects(`${IMPORTS_PREFIX}*/_plan/*`), props.landing.arnForObjects(`${LOGWORK_PREFIX}*/report*.json`)] }));
    role.addToPrincipalPolicy(new iam.PolicyStatement({ actions: ['states:StartExecution'], resources: [ingestMachineArn(config), logrunMachineArn(config)] }));
    role.addToPrincipalPolicy(new iam.PolicyStatement({
      actions: ['states:DescribeExecution', 'states:StopExecution'],
      resources: [`arn:aws:states:${config.region}:${config.account}:execution:ceap-${config.stage}-ingest:*`, `arn:aws:states:${config.region}:${config.account}:execution:${logrunMachineName(config)}/*`],
    }));
    role.addToPrincipalPolicy(new iam.PolicyStatement({
      actions: ['events:PutTargets', 'events:PutRule', 'events:DescribeRule'],
      resources: [`arn:aws:events:${config.region}:${config.account}:rule/StepFunctionsGetEventsForStepFunctionsExecutionRule`],
    }));
    props.key.grantDecrypt(role);
    Validations.of(role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'The plan and report reads stop at imports/ and logwork/, the map children are this machine only, the ingest child is one machine, and X-Ray and log delivery need *.',
    });
  }
}

/** logsEnvironment is what the copier and the logwork Lambda read about log runs. */
export function logsEnvironment(config: StageConfig, props: { landing: s3.IBucket }): Record<string, string> {
  return {
    CEAP_LANDING_BUCKET: props.landing.bucketName,
    CEAP_ACCOUNT: config.account,
    CEAP_TABLE_NAME: `ceap-${config.stage}-state`,
    CEAP_LOGS_OVERLAP_MINUTES: String(config.logs.overlapMinutes),
    CEAP_LOGS_ARCHIVE_MAX_BYTES: String(config.logs.archiveMaxBytes),
    CEAP_LOGS_MAX_OBJECTS: String(config.imports.maxObjectsLogs),
    CEAP_LOGS_LINES_PER_WORKER_SECOND: String(config.logs.linesPerWorkerSecond),
    CEAP_LOGS_TARGET_MINUTES: String(config.logs.targetMinutes),
  };
}

/** buildCopierLogStatements let the copier read the bookmark and the ledger of a log dataset, nothing else in the table. */
export function buildCopierLogStatements(config: StageConfig): iam.PolicyStatement[] {
  const table = `arn:aws:dynamodb:${config.region}:${config.account}:table/ceap-${config.stage}-state`;
  return [
    new iam.PolicyStatement({
      actions: ['dynamodb:GetItem', 'dynamodb:Query'],
      resources: [table],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['LOGBM#*', 'LOGFILE#*'] } },
    }),
    new iam.PolicyStatement({
      actions: ['kms:Decrypt'],
      resources: [`arn:aws:kms:${config.region}:${config.account}:key/*`],
      conditions: { StringEquals: { 'kms:ViaService': `dynamodb.${config.region}.amazonaws.com` } },
    }),
  ];
}

function invoke(fn: string, payload: string, next: string | undefined, assign?: Record<string, string>): State {
  return {
    Type: 'Task',
    Resource: 'arn:aws:states:::lambda:invoke',
    Arguments: { FunctionName: fn, Payload: payload },
    Output: '{% $states.input %}',
    Retry: LAMBDA_RETRY,
    ...(assign ? { Assign: assign } : {}),
    Catch: failTo('RecordFailure'),
    ...(next ? { Next: next } : { End: true }),
  };
}

function updateVersion(table: dynamodb.ITableV2, update: string, values: Record<string, unknown>, next: string, extra: State = {}): State {
  return {
    Type: 'Task',
    Resource: 'arn:aws:states:::dynamodb:updateItem',
    Arguments: {
      TableName: table.tableName,
      Key: `{% ${VERSION_KEY} %}`,
      UpdateExpression: update,
      ConditionExpression: 'attribute_exists(pk)',
      ...(update.includes('#s') ? { ExpressionAttributeNames: { '#s': 'status' } } : {}),
      ExpressionAttributeValues: values,
      ...((extra.Arguments as State) ?? {}),
    },
    Output: '{% $states.input %}',
    ...Object.fromEntries(Object.entries(extra).filter(([k]) => k !== 'Arguments')),
    Next: next,
  };
}

function copyMap(config: StageConfig, landing: s3.IBucket, copier: string, file: string, batched: boolean, next: string): State {
  const child = batched
    ? "{% {'op': 'copy', 'source': $states.input.BatchInput.source, 'items': $states.input.Items} %}"
    : "{% {'op': 'complete', 'source': {}, 'complete': $states.input} %}";
  const step = batched ? 'CopyBatch' : 'CompleteUpload';
  return {
    Type: 'Map',
    ItemReader: { Resource: 'arn:aws:states:::s3:getObject', ReaderConfig: { InputType: 'JSON' }, Arguments: { Bucket: landing.bucketName, Key: `{% ${PLAN} & '${file}' %}` } },
    ...(batched ? { ItemBatcher: { MaxItemsPerBatch: COPY_BATCH, BatchInput: { source: '{% $source %}' } } } : {}),
    MaxConcurrency: config.imports.copyConcurrency,
    ToleratedFailureCount: 0,
    ItemProcessor: {
      ProcessorConfig: { Mode: 'DISTRIBUTED', ExecutionType: 'STANDARD' },
      StartAt: step,
      States: {
        [step]: {
          Type: 'Task', Resource: 'arn:aws:states:::lambda:invoke', Arguments: { FunctionName: copier, Payload: child }, Output: '{% $states.result.Payload %}', End: true,
          Retry: [{ ErrorEquals: ['SourceChanged'], MaxAttempts: 0 }, { ErrorEquals: ['States.ALL'], IntervalSeconds: 5, BackoffRate: 2, MaxAttempts: 3, JitterStrategy: 'FULL' }],
        },
      },
    },
    Output: '{% $states.input %}',
    Catch: [{ ErrorEquals: ['States.ALL'], Next: 'AbortUploads', Output: '{% $states.errorOutput %}' }],
    Next: next,
  };
}

function glueRun(config: StageConfig, landing: string, mode: string, workers: string, minutes: string, next: string): State {
  const staging = STAGING(landing);
  return {
    Type: 'Task',
    Resource: 'arn:aws:states:::glue:startJobRun.sync',
    Arguments: {
      JobName: logsJobName(config),
      Arguments: {
        '--dataset_id': '{% $id %}',
        '--run': '{% $string($run) %}',
        '--mode': mode,
        '--input_uri': `{% ${staging} & '_input.json' %}`,
        '--staging_uri': `{% ${staging} %}`,
        '--state_uri': `{% 's3://${landing}/${LOGSTATE_PREFIX}' & $id & '/drain3.state' %}`,
        '--time_field': "{% $timeField ? $timeField : 'none' %}",
        '--unit': '{% $unit %}',
        ...gatedArgs(mode === 'first' ? 'logs' : 'logs-second', RECORD),
      },
      WorkerType: 'G.1X',
      NumberOfWorkers: `{% ${workers} %}`,
      Timeout: `{% ${minutes} %}`,
      ...(config.logs.flex ? { ExecutionClass: 'FLEX' } : {}),
    },
    TimeoutSeconds: `{% ${minutes} * 60 + ${STATE_SLACK_SECONDS} %}`,
    Retry: [{ ErrorEquals: ['Glue.ConcurrentRunsExceededException'], IntervalSeconds: 30, BackoffRate: 2, MaxAttempts: 6, JitterStrategy: 'FULL' }],
    Output: '{% $states.input %}',
    Catch: failTo('RecordFailure'),
    Next: next,
  };
}

function readReport(landing: string, name: string, next: string): State {
  return {
    Type: 'Task',
    Resource: 'arn:aws:states:::aws-sdk:s3:getObject',
    Arguments: { Bucket: landing, Key: `{% 'logwork/' & $id & '/' & $string($run) & '/${name}' %}` },
    Assign: { report: '{% $parse($states.result.Body) %}' },
    Output: '{% $states.input %}',
    Catch: failTo('RecordFailure'),
    Next: next,
  };
}

function entryStates(table: dynamodb.ITableV2): Record<string, State> {
  return {
    ReadInput: {
      Type: 'Pass',
      Assign: {
        id: '{% $states.input.dataset %}', run: '{% $states.input.run %}', source: '{% $states.input.source %}',
        timeField: "{% $exists($states.input.timeField) ? $states.input.timeField : '' %}", prior: 'PENDING_UPLOAD',
      },
      Next: 'ReadOwnerUnit',
    },
    ReadOwnerUnit: {
      Type: 'Task',
      Resource: 'arn:aws:states:::dynamodb:getItem',
      Arguments: { TableName: table.tableName, Key: `{% ${OWNER_KEY} %}` },
      Assign: { unit: `{% $exists($states.result.Item.unit) ? $states.result.Item.unit.S : '${ROOT_UNIT}' %}` },
      Output: '{% $states.input %}',
      Catch: failTo('RecordFailure'),
      Next: 'PickRerun',
    },
    PickRerun: { Type: 'Choice', Choices: [{ Condition: '{% $exists($states.input.rerun) and $states.input.rerun = true %}', Next: 'MarkRunning' }], Default: 'ListLogs' },
  };
}

function listStates(table: dynamodb.ITableV2, copier: string): Record<string, State> {
  return {
    ListLogs: {
      ...invoke(copier, "{% {'op': 'loglist', 'source': $source, 'dataset': $id, 'run': $run} %}", 'PickNoFiles', { listing: '{% $states.result.Payload.listing %}' }),
      Retry: [...LAMBDA_RETRY, { ErrorEquals: ['States.TaskFailed'], IntervalSeconds: 20, BackoffRate: 2, MaxAttempts: 2 }],
    },
    PickNoFiles: { Type: 'Choice', Choices: [{ Condition: '{% $listing.objects = 0 %}', Next: 'NoNewFiles' }], Default: 'MarkRunning' },
    NoNewFiles: { Type: 'Succeed', Comment: 'A run with no new files ends here and starts no Glue job.' },
    MarkRunning: updateVersion(table, 'SET #s = :s, #f = :f, kind = :k, runNow = :r, updatedAt = :t', {
      ':s': { S: 'COPYING' }, ':f': { S: 'parquet' }, ':k': { S: 'append' }, ':r': { N: '{% $string($run) %}' }, ':t': { S: NOW },
      ':ing': { S: 'INGESTING' }, ':prof': { S: 'PROFILING' },
    }, 'PickCopy', {
      Arguments: { ConditionExpression: 'attribute_exists(pk) AND #s <> :ing AND #s <> :prof', ExpressionAttributeNames: { '#s': 'status', '#f': 'format' }, ReturnValues: 'UPDATED_OLD' },
      Assign: { prior: '{% $states.result.Attributes.status.S %}' },
      Catch: [{ ErrorEquals: ['DynamoDb.ConditionalCheckFailedException'], Next: 'Busy' }, ...failTo('RecordFailure')],
    }),
    Busy: { Type: 'Fail', Error: 'Busy', Cause: 'another run of this log dataset is ingesting' },
    PickCopy: { Type: 'Choice', Choices: [{ Condition: '{% $exists($states.input.rerun) and $states.input.rerun = true %}', Next: 'GateUnpack' }], Default: 'GateCopy' },
  };
}

function copyStates(config: StageConfig, landing: s3.IBucket, fns: { copier: string; gate: string }): Record<string, State> {
  return {
    GateCopy: gateJson(fns.gate, { step: 'copy', timeoutMinutes: 12 * 60, usd: '{% $max([$listing.estimate.usd, 0.0001]) %}', record: RECORD }, 'Copy', 'RecordFailure'),
    Copy: copyMap(config, landing, fns.copier, 'items.json', true, 'Complete'),
    Complete: copyMap(config, landing, fns.copier, 'completes.json', false, 'SettleCopy'),
    SettleCopy: settleJson(fns.gate, 'copy', '{% $max([$listing.estimate.usd, 0.0001]) %}', 'GateUnpack', RECORD),
    AbortUploads: {
      Type: 'Task', Resource: 'arn:aws:states:::lambda:invoke', Arguments: { FunctionName: fns.copier, Payload: "{% {'op': 'abort', 'dataset': $id, 'version': $run} %}" },
      Output: '{% $states.input %}', Catch: [{ ErrorEquals: ['States.ALL'], Next: 'RecordFailure', Output: '{% $states.input %}' }], Next: 'RecordFailure',
    },
  };
}

function jobStates(config: StageConfig, table: dynamodb.ITableV2, landing: s3.IBucket, fns: { logwork: string; gate: string }): Record<string, State> {
  const rate = config.logs.linesPerWorkerSecond;
  const flex = config.logs.flex ? { executionClass: 'FLEX' as const } : {};
  const secondMinutes = `$max([${MIN_RUN_MINUTES}, $ceil(($min([$report.other_lines, ${SECOND_PASS_LINES}]) / (2 * ${rate} * 3600) + 0.1) * 120)])`;
  const skip = "{% 'the second mining pass of run ' & $string($run) & ' did not run: ' & $string($round($report.otherShare * 100, 1)) & '% of its lines matched no event type. ' & ($contains($string($states.input.Cause), 'errorMessage') ? $string($parse($states.input.Cause).errorMessage) : $string($states.input.Error)) %}";
  return {
    GateUnpack: gateJson(fns.gate, { step: 'unpack', timeoutMinutes: 15, usd: UNPACK_USD, record: RECORD }, 'Unpack', 'RecordFailure'),
    Unpack: invoke(fns.logwork, "{% {'op': 'unpack', 'dataset': $id, 'run': $run} %}", 'SettleUnpack', { input: '{% $states.result.Payload.input %}' }),
    SettleUnpack: settleJson(fns.gate, 'unpack', UNPACK_USD, 'GateLogs', RECORD),
    GateLogs: gateJson(fns.gate, { step: 'logs', job: logsJobName(config), workers: '{% $input.estimate.workers %}', ...flex, timeoutMinutes: '{% $input.minutes %}', record: RECORD }, 'RunLogs', 'RecordFailure'),
    RunLogs: glueRun(config, landing.bucketName, 'first', '$input.estimate.workers', '$input.minutes', 'ReadReport'),
    ReadReport: readReport(landing.bucketName, 'report.json', 'PickSecond'),
    PickSecond: { Type: 'Choice', Choices: [{ Condition: '{% $report.secondPass = true %}', Next: 'GateSecond' }], Default: 'StartIngest' },
    GateSecond: gateJson(fns.gate, { step: 'logs-second', job: logsJobName(config), workers: 2, ...flex, timeoutMinutes: `{% ${secondMinutes} %}`, record: RECORD }, 'RunSecond', 'RecordSecondSkipped'),
    RunSecond: glueRun(config, landing.bucketName, 'second', '2', secondMinutes, 'StartIngest'),
    RecordSecondSkipped: updateVersion(table, 'SET skipped = list_append(if_not_exists(skipped, :none), :one)', {
      ':none': { L: [] }, ':one': { L: [{ M: { step: { S: 'logs second pass' }, reason: { S: skip } } }] },
    }, 'StartIngest', { Catch: failTo('RecordFailure') }),
  };
}

function ingestStates(config: StageConfig, table: dynamodb.ITableV2, landing: s3.IBucket, logwork: string): Record<string, State> {
  const staging = STAGING(landing.bucketName);
  return {
    StartIngest: {
      Type: 'Task',
      Resource: 'arn:aws:states:::states:startExecution.sync:2',
      Arguments: {
        StateMachineArn: ingestMachineArn(config),
        Input: `{% {'logs': {'id': $id, 'version': 1, 'run': $run, 'sourceUri': ${staging} & 'events/', 'manifestUri': ${staging} & 'events.json'}} %}`,
      },
      Output: '{% $states.input %}',
      Catch: failTo('KeepIngestReason'),
      Next: 'Commit',
    },
    Commit: invoke(logwork, "{% {'op': 'logcommit', 'dataset': $id, 'run': $run} %}", 'RecordRun', { commit: '{% $states.result.Payload.commit %}' }),
    RecordRun: updateVersion(table, 'SET runs = :r', { ':r': { N: '{% $string($run) %}' } }, 'EndRun', {
      Arguments: { ConditionExpression: 'attribute_exists(pk) AND (attribute_not_exists(runs) OR runs < :r)' },
      Catch: [{ ErrorEquals: ['DynamoDb.ConditionalCheckFailedException'], Next: 'EndRun', Output: '{% $states.input %}' }, ...failTo('RecordFailure')],
    }),
    EndRun: updateVersion(table, 'SET updatedAt = :t REMOVE runNow', { ':t': { S: NOW } }, 'PickAttention', { Catch: failTo('RecordFailure') }),
    PickAttention: { Type: 'Choice', Choices: [{ Condition: "{% $exists($commit.attention) and $commit.attention != '' %}", Next: 'RecordAttention' }], Default: 'Committed' },
    RecordAttention: updateVersion(table, 'SET skipped = list_append(if_not_exists(skipped, :none), :one)', {
      ':none': { L: [] }, ':one': { L: [{ M: { step: { S: 'event types' }, reason: { S: '{% $commit.attention %}' } } }] },
    }, 'Committed', { Catch: failTo('RecordFailure') }),
    Committed: { Type: 'Succeed' },
  };
}

function failStates(table: dynamodb.ITableV2): Record<string, State> {
  const status = "{% $prior = 'READY' ? 'READY' : 'FAILED' %}";
  return {
    RecordFailure: {
      ...updateVersion(table, 'SET #s = :s, reason = :why, updatedAt = :t REMOVE runNow', {
        ':s': { S: status }, ':why': { S: RUN_FAILURE_REASON }, ':t': { S: NOW },
      }, 'RunFailed'),
      Catch: [{ ErrorEquals: ['States.ALL'], Next: 'RunFailed' }],
    },
    KeepIngestReason: {
      ...updateVersion(table, 'SET #s = :s, updatedAt = :t REMOVE runNow', { ':s': { S: status }, ':t': { S: NOW } }, 'RunFailed'),
      Catch: [{ ErrorEquals: ['States.ALL'], Next: 'RunFailed' }],
    },
    RunFailed: { Type: 'Fail', Error: 'LogRunFailed' },
  };
}

/** buildLogsDefinition writes the log run state machine in JSONata; every step that reads bytes has a gate before it. */
export function buildLogsDefinition(config: StageConfig, props: { table: dynamodb.ITableV2; landing: s3.IBucket }, fns: { copier: string; logwork: string; gate: string }): State {
  const { table, landing } = props;
  return {
    QueryLanguage: 'JSONata',
    StartAt: 'ReadInput',
    States: {
      ...entryStates(table),
      ...listStates(table, fns.copier),
      ...copyStates(config, landing, fns),
      ...jobStates(config, table, landing, fns),
      ...ingestStates(config, table, landing, fns.logwork),
      ...failStates(table),
    },
  };
}

/** grantLogRuns lets the worker start a log run on a logs connector's handoff: read the source, take a run number. */
export function grantLogRuns(worker: lambda.Function, config: StageConfig, table: dynamodb.ITableV2): void {
  worker.addEnvironment('CEAP_LOGRUN_STATE_MACHINE', logrunMachineArn(config));
  worker.addToRolePolicy(new iam.PolicyStatement({ actions: ['states:StartExecution'], resources: [logrunMachineArn(config)] }));
  worker.addToRolePolicy(new iam.PolicyStatement({
    actions: ['dynamodb:GetItem', 'dynamodb:UpdateItem'],
    resources: [table.tableArn],
    conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['LOGBM#*', 'SOURCE#*'] } },
  }));
}
