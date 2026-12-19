import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { UNIT_ARG, readOwnerUnit } from './owner-unit';
import { anomalyJobName } from './anomaly-job';
import { ChecksWorkflow, recordChecksSkipped } from './checks-workflow';
import { ImportWorkflow } from './import-workflow';
import { LogsWorkflow, buildCopierLogStatements, logsEnvironment } from './logs-workflow';
import { NAMESPACE } from './data-stack';
import { SUMMARY_PREFIX, UPLOADS_PREFIX, checksJobName, cubeJobName, verifyName } from './ingest-jobs';
import { cubeStep } from './cube-step';
import { grantGlueRuns, sizedRun, tableMinutes, tableWorkers } from './glue-run';
import { gateState, gatedArgs } from './gate-state';
import { StageConfig } from './stage-config';


const ITEM_KEY =
  "{% {'pk': {'S': 'DATASET#' & $id}, 'sk': {'S': 'VERSION#' & $formatNumber($version, '000000')}} %}";
const READY_COUNTS = {
  rowCount: { N: '{% $string($summary.rowCount) %}' },
  columnCount: { N: '{% $string($summary.columnCount) %}' },
};
const NOW = '{% $states.context.State.EnteredTime %}';
export const FLOW_START = '{% $states.context.Execution.StartTime %}';
export const INGEST_EXECUTION = '{% $states.context.Execution.Id %}';
const EXPECTED = {
  rows: { N: '{% $string($size.rows) %}' },
  ingestMinutes: { N: '{% $string($exists($size.ingest.hours) ? $round($size.ingest.hours * 60, 1) : 0) %}' },
  profileMinutes: { N: '{% $string($exists($size.profile.hours) ? $round($size.profile.hours * 60, 1) : 0) %}' },
  ingestTimeoutMinutes: { N: '{% $string($size.ingestMinutes) %}' },
  profileTimeoutMinutes: { N: '{% $string($size.profileMinutes) %}' },
};
const VERSION_RECORD = { pk: "'DATASET#' & $id", sk: "'VERSION#' & $formatNumber($version, '000000')" };
export const FAILURE_REASON = [
  "{% ($cause := $exists($states.input.Cause) ? $string($states.input.Cause) : '';",
  " $glue := $contains($cause, '\"ErrorMessage\"') ? $parse($cause).ErrorMessage : '';",
  " $lambda := $contains($cause, '\"errorMessage\"') ? $parse($cause).errorMessage : '';",
  " $message := $glue ? $string($glue) : ($lambda ? $string($lambda) : ($states.input.Error & ($cause = '' ? '' : ': ' & $cause)));",
  ' $substring($message, 0, 1000)) %}',
].join('');
export const DATASET_READY = 'DatasetReady';
export const GLUE_BUSY_RETRY: sfn.RetryProps = {
  errors: ['Glue.ConcurrentRunsExceededException'],
  interval: Duration.seconds(30),
  backoffRate: 2,
  maxAttempts: 6,
  maxDelay: Duration.minutes(5),
  jitterStrategy: sfn.JitterType.FULL,
};
export const LOG_PARAM_COLUMNS = 'param_1,param_2,param_3,param_4,param_5,param_6,param_7,param_8,param_types';
const NO_RUN = { run: 'none', skipDetect: 'none' };
export const SCHEMA_FAILURE_REASON = "{% 'the schema proposal failed: ' & $states.input.Error %}";

export interface IngestWorkflowProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  landing: s3.IBucket;
  artifacts: s3.IBucket;
  ingestJobName: string;
  profileJobName: string;
  proposer: lambda.IFunction;
  copierCode: lambda.Code;
  apiFunctionArn: string;
  tableBucketArn: string;
  bus: events.IEventBus;
  removalPolicy: RemovalPolicy;
  gate: lambda.IFunction;
}

export class IngestWorkflow extends Construct {
  readonly stateMachine: sfn.StateMachine;
  readonly rule: events.Rule;
  readonly checks: ChecksWorkflow;
  readonly imports: ImportWorkflow;
  readonly logs: LogsWorkflow;

  constructor(scope: Construct, id: string, props: IngestWorkflowProps) {
    super(scope, id);
    const { config } = props;
    const logGroup = new logs.LogGroup(this, 'Logs', {
      logGroupName: `/aws/vendedlogs/states/ceap-${config.stage}-ingest`,
      retention: logs.RetentionDays.ONE_MONTH,
      removalPolicy: props.removalPolicy,
    });
    this.stateMachine = new sfn.StateMachine(this, 'StateMachine', {
      stateMachineName: `ceap-${config.stage}-ingest`,
      queryLanguage: sfn.QueryLanguage.JSONATA,
      definitionBody: sfn.DefinitionBody.fromChainable(this.buildDefinition(props)),
      timeout: Duration.hours(config.ingest.maxHours),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
    props.key.grantEncryptDecrypt(this.stateMachine);
    grantGlueRuns(this.stateMachine.role, config, [props.ingestJobName, props.profileJobName, checksJobName(config), anomalyJobName(config), cubeJobName(config)]);
    Validations.of(this.stateMachine.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason:
        'CDK grants KMS key actions with wildcards on the stage key only, X-Ray and log delivery need *, the summary read is limited to the ingest/ prefix, and the proposer and verify invokes cover their versions.',
    });
    this.rule = new events.Rule(this, 'UploadRule', {
      ruleName: `ceap-${config.stage}-upload`,
      eventPattern: {
        source: ['aws.s3'],
        detailType: ['Object Created'],
        detail: { bucket: { name: [props.landing.bucketName] }, object: { key: [{ prefix: UPLOADS_PREFIX }] } },
      },
      targets: [new targets.SfnStateMachine(this.stateMachine)],
    });
    this.checks = new ChecksWorkflow(this, 'Checks', props);
    this.imports = new ImportWorkflow(this, 'Import', props);
    this.logs = new LogsWorkflow(this, 'LogRuns', { ...props, copier: this.imports.copier });
    Object.entries(logsEnvironment(config, props)).forEach(([k, v]) => this.imports.copier.addEnvironment(k, v));
    buildCopierLogStatements(config).forEach((st) => this.imports.copier.addToRolePolicy(st));
  }

  private buildDefinition(props: IngestWorkflowProps): sfn.IChainable {
    const cube = cubeStep(this, { ...props, job: cubeJobName(props.config) }, this.mineQuestions(props, this.refreshHome(props, new sfn.Succeed(this, 'Ready'))));
    const anomaly = this.runGlueStep(props, anomalyJobName(props.config), 'RunAnomaly', 'AnomalyFailed', 'the anomaly check', cube);
    const checks = this.runGlueStep(props, checksJobName(props.config), 'RunChecks', 'ChecksFailed', 'the checks', anomaly);
    const failed = this.markStatus(props, 'RecordFailure', 'FAILED', { reason: FAILURE_REASON });
    failed.next(sfn.Fail.jsonata(this, 'IngestFailed', { error: 'IngestFailed', cause: "{% $exists($states.input.Error) ? $states.input.Error : 'the ingest failed; the version item names why' %}" }));
    const catchInto = <T extends sfn.TaskStateBase | sfn.CustomState>(task: T): T =>
      task.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' }) as T;
    const ingesting = this.markStatus(props, 'MarkIngesting', 'INGESTING', {}, '#s IN (:pending, :copying)', true);
    ingesting.addCatch(sfn.Fail.jsonata(this, 'NotPending', { error: 'NotPending' }), {
      errors: ['DynamoDb.ConditionalCheckFailedException'],
    });
    const propose = this.proposeSchema(props, checks);
    propose.next(checks);
    const owner = readOwnerUnit(this, 'ReadOwnerUnit', props.table.tableName, props.table.tableArn, "'DATASET#' & $id");
    const pick = sfn.Choice.jsonata(this, 'PickInput')
      .when(sfn.Condition.jsonata('{% $exists($states.input.logs) %}'), this.parseLogs().next(owner))
      .when(sfn.Condition.jsonata('{% $exists($states.input.import) %}'), this.parseImport().next(owner))
      .otherwise(this.parseUpload().next(owner));
    const sized = catchInto(this.gateJob(props, 'Ingest', props.ingestJobName, 'ingest', '$size.ingest.workers', '$size.ingestMinutes'));
    const refuse = sfn.Pass.jsonata(this, 'RefuseCeiling', { outputs: { Error: 'OverCeiling', Cause: ceilingReason(props.config) } });
    refuse.next(failed);
    owner.next(ingesting)
      .next(catchInto(this.sizeInput(props))).next(catchInto(this.recordSizing(props)))
      .next(sfn.Choice.jsonata(this, 'CheckCeiling')
        .when(sfn.Condition.jsonata(`{% $size.ingestMinutes + $size.profileMinutes > ${props.config.ingest.maxHours * 60} %}`), refuse)
        .otherwise(sized));
    sized
      .next(catchInto(this.runJob(props.ingestJobName, 'RunIngest', '$size.ingest.workers', '$size.ingestMinutes', {
        '--manifest_uri': '{% $manifestUri %}', '--schemas_uri': buildSchemasUri(props.artifacts), ...gatedArgs('ingest', VERSION_RECORD),
      })))
      .next(catchInto(this.markStatus(props, 'MarkProfiling', 'PROFILING', {})))
      .next(catchInto(this.gateJob(props, 'Profile', props.profileJobName, 'profile', '$size.profile.workers', '$size.profileMinutes')))
      .next(catchInto(this.runJob(props.profileJobName, 'RunProfile', '$size.profile.workers', '$size.profileMinutes', { '--summary_uri': buildSummaryUri(props.artifacts), ...gatedArgs('profile', VERSION_RECORD) })))
      .next(catchInto(this.readSummary(props)))
      .next(catchInto(this.keepSnapshots(props)))
      .next(catchInto(this.markStatus(props, 'MarkReady', 'READY', READY_COUNTS)))
      .next(this.sendReady(props, propose));
    return pick;
  }

  private gateJob(props: IngestWorkflowProps, id: string, job: string, step: string, workers: string, minutes: string): tasks.LambdaInvoke {
    return gateState(this, id, props.gate, { step, job, workers: `{% ${workers} %}`, timeoutMinutes: `{% ${minutes} %}`, record: VERSION_RECORD });
  }

  // sizeInput counts the rows the ingest reads, from Parquet footers or CSV bytes, as the ingest role, the only role that reads landed bytes.
  private sizeInput(props: IngestWorkflowProps): tasks.LambdaInvoke {
    const verify = lambda.Function.fromFunctionName(this, 'Verify', verifyName(props.config));
    const prefix = `$substringAfter($sourceUri, 's3://${props.landing.bucketName}/')`;
    return tasks.LambdaInvoke.jsonata(this, 'SizeInput', {
      lambdaFunction: verify,
      payload: sfn.TaskInput.fromObject({ op: 'size', prefix: `{% ${prefix} %}`, format: '{% $format %}' }),
      taskTimeout: sfn.Timeout.duration(Duration.seconds(900)),
      assign: { size: '{% $states.result.Payload.sizing %}' },
      outputs: '{% $states.input %}',
    });
  }

  // recordSizing keeps the sizing estimate on the version item, so the Summary shows the expected time next to the measured one.
  private recordSizing(props: IngestWorkflowProps): tasks.CallAwsService {
    return tasks.CallAwsService.jsonata(this, 'RecordSizing', {
      service: 'dynamodb',
      action: 'updateItem',
      iamResources: [props.table.tableArn],
      iamAction: 'dynamodb:UpdateItem',
      parameters: {
        TableName: props.table.tableName,
        Key: ITEM_KEY,
        UpdateExpression: 'SET expected = :e',
        ConditionExpression: 'attribute_exists(pk)',
        ExpressionAttributeValues: { ':e': { M: EXPECTED } },
      },
      outputs: '{% $states.input %}',
    });
  }

  private runGlueStep(props: IngestWorkflowProps, job: string, id: string, failedId: string, step: string, next: sfn.IChainable): sfn.IChainable {
    const cost = id.replace(/^Run/, '').toLowerCase();
    const rows = '$summary.rowCount';
    const [workers, minutes] = [tableWorkers(props.config, rows), tableMinutes(props.config, rows)];
    const checks = sizedRun(this, id, { job, workers, minutes,
      args: { '--dataset_id': '{% $id %}', '--dataset_version': '{% $string($version) %}', '--unit': UNIT_ARG, ...gatedArgs(cost, VERSION_RECORD) } });
    checks.addRetry(GLUE_BUSY_RETRY);
    const failed = recordChecksSkipped(this, failedId, props.table, step, minutes);
    failed.next(next);
    checks.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    checks.next(next);
    const gate = this.gateJob(props, id.replace(/^Run/, ''), job, cost, workers, minutes);
    gate.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    gate.next(checks);
    return gate;
  }

  // A pin reads its numbers again on the snapshot it stored, so S3 Tables must never expire a dataset table's snapshots.
  private keepSnapshots(props: IngestWorkflowProps): tasks.CallAwsService {
    return tasks.CallAwsService.jsonata(this, 'KeepSnapshots', {
      service: 's3tables',
      action: 'putTableMaintenanceConfiguration',
      iamResources: [`${props.tableBucketArn}/table/*`],
      iamAction: 's3tables:PutTableMaintenanceConfiguration',
      parameters: {
        TableBucketARN: props.tableBucketArn,
        Namespace: NAMESPACE,
        Name: "{% 'ds_' & $id %}",
        Type: 'icebergSnapshotManagement',
        Value: { Status: 'disabled' },
      },
      outputs: '{% $states.input %}',
    });
  }

  private sendReady(props: IngestWorkflowProps, next: sfn.IChainable): tasks.EventBridgePutEvents {
    const send = tasks.EventBridgePutEvents.jsonata(this, 'SendDatasetReady', {
      entries: [
        {
          eventBus: props.bus,
          source: 'ceap',
          detailType: DATASET_READY,
          detail: sfn.TaskInput.fromObject({
            account: props.config.account,
            dataset: '{% $id %}',
            version: '{% $version %}',
            readyAt: NOW,
          }),
        },
      ],
      outputs: '{% $states.input %}',
    });
    send.addCatch(next, { errors: [sfn.Errors.ALL], outputs: '{% $states.input %}' });
    send.next(next);
    return send;
  }

  private mineQuestions(props: IngestWorkflowProps, next: sfn.IChainable): sfn.TaskStateBase {
    const mine = tasks.CallAwsService.jsonata(this, 'MineQuestions', {
      service: 'lambda',
      action: 'invoke',
      iamResources: [props.apiFunctionArn],
      iamAction: 'lambda:InvokeFunction',
      parameters: { FunctionName: props.apiFunctionArn, InvocationType: 'Event', Payload: "{% $string({'mineQuestions': $id}) %}" },
    });
    mine.addCatch(next, { errors: [sfn.Errors.ALL], outputs: '{% $states.input %}' });
    mine.next(next);
    return mine;
  }

  private refreshHome(props: IngestWorkflowProps, next: sfn.IChainable): sfn.TaskStateBase {
    const refresh = tasks.CallAwsService.jsonata(this, 'RefreshHome', {
      service: 'lambda',
      action: 'invoke',
      iamResources: [props.apiFunctionArn],
      iamAction: 'lambda:InvokeFunction',
      parameters: { FunctionName: props.apiFunctionArn, InvocationType: 'Event', Payload: "{% $string({'refreshHome': $id}) %}" },
    });
    refresh.addCatch(next, { errors: [sfn.Errors.ALL], outputs: '{% $states.input %}' });
    refresh.next(next);
    return refresh;
  }

  private proposeSchema(props: IngestWorkflowProps, ready: sfn.IChainable): sfn.TaskStateBase {
    const propose = tasks.LambdaInvoke.jsonata(this, 'ProposeSchema', {
      lambdaFunction: props.proposer,
      payload: sfn.TaskInput.fromObject({ datasetId: '{% $id %}', version: '{% $version %}' }),
      taskTimeout: sfn.Timeout.duration(Duration.seconds(90)),
    });
    const record = tasks.CallAwsService.jsonata(this, 'RecordSchemaFailure', {
      service: 'dynamodb',
      action: 'updateItem',
      iamResources: [props.table.tableArn],
      iamAction: 'dynamodb:UpdateItem',
      parameters: {
        TableName: props.table.tableName,
        Key: ITEM_KEY,
        UpdateExpression: 'SET schemaStatus = :ss, #schema = :sc',
        ConditionExpression: '#s = :ready',
        ExpressionAttributeNames: { '#s': 'status', '#schema': 'schema' },
        ExpressionAttributeValues: {
          ':ss': { S: 'NEEDS_INPUT' },
          ':ready': { S: 'READY' },
          ':sc': { M: { source: { S: 'rules' }, reasons: { L: [{ S: SCHEMA_FAILURE_REASON }] } } },
        },
      },
    });
    record.next(ready);
    return propose.addCatch(record, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
  }

  // parseLogs reads one log run: its event rows add run r to version 1, and ingest skips personal detection on the
  // typed parameters, which the log job already hashed.
  private parseLogs(): sfn.Pass {
    return sfn.Pass.jsonata(this, 'ParseLogs', {
      assign: {
        id: '{% $states.input.logs.id %}',
        version: '{% $number($states.input.logs.version) %}',
        sourceUri: '{% $states.input.logs.sourceUri %}',
        manifestUri: '{% $states.input.logs.manifestUri %}',
        run: '{% $string($states.input.logs.run) %}',
        skipDetect: LOG_PARAM_COLUMNS,
      },
    });
  }

  private parseImport(): sfn.Pass {
    return sfn.Pass.jsonata(this, 'ParseImport', {
      assign: {
        id: '{% $states.input.import.id %}',
        version: '{% $number($states.input.import.version) %}',
        sourceUri: '{% $states.input.import.sourceUri %}',
        manifestUri: "{% $replace($states.input.import.sourceUri, /data\\/$/, '_manifest.json') %}",
        ...NO_RUN,
      },
    });
  }

  private parseUpload(): sfn.Pass {
    const key = '$states.input.detail.object.key';
    return sfn.Pass.jsonata(this, 'ParseUpload', {
      assign: {
        id: `{% $split(${key}, '/')[1] %}`,
        version: `{% $number($split(${key}, '/')[2]) %}`,
        sourceUri: `{% 's3://' & $states.input.detail.bucket.name & '/' & ${key} %}`,
        manifestUri: 'none',
        ...NO_RUN,
      },
    });
  }

  private markStatus(
    props: IngestWorkflowProps,
    id: string,
    status: string,
    extra: Record<string, unknown>,
    condition?: string,
    flowStart?: boolean,
  ): sfn.TaskStateBase {
    const values: Record<string, unknown> = { ':s': { S: status }, ':t': { S: NOW } };
    let update = 'SET #s = :s, updatedAt = :t';
    if (flowStart) {
      Object.assign(values, { ':fs': { S: FLOW_START }, ':ex': { S: INGEST_EXECUTION } });
      update += ', flowStartedAt = if_not_exists(flowStartedAt, :fs), ingestExecution = :ex';
    }
    for (const [name, value] of Object.entries(extra)) {
      values[`:${name}`] = typeof value === 'string' ? { S: value } : value;
      update += `, ${name} = :${name}`;
    }
    if (condition) {
      values[':pending'] = { S: 'PENDING_UPLOAD' };
      values[':copying'] = { S: 'COPYING' };
    }
    const task = tasks.CallAwsService.jsonata(this, id, {
      service: 'dynamodb',
      action: 'updateItem',
      iamResources: [props.table.tableArn],
      iamAction: 'dynamodb:UpdateItem',
      parameters: {
        TableName: props.table.tableName,
        Key: ITEM_KEY,
        UpdateExpression: status === 'READY' ? `${update} REMOVE reason` : update,
        ConditionExpression: condition ?? 'attribute_exists(pk)',
        ExpressionAttributeNames: { '#s': 'status' },
        ExpressionAttributeValues: values,
        ReturnValues: 'ALL_NEW',
      },
      assign: { format: '{% $states.result.Attributes.format.S %}' },
    });
    return task.addRetry({ errors: ['DynamoDb.ProvisionedThroughputExceededException', 'DynamoDb.InternalServerErrorException'] });
  }

  private runJob(jobName: string, id: string, workers: string, minutes: string, extra: Record<string, string>): sfn.CustomState {
    const run = sizedRun(this, id, { job: jobName, workers, minutes, args: {
      '--dataset_id': '{% $id %}',
      '--dataset_version': '{% $string($version) %}',
      '--source_uri': '{% $sourceUri %}',
      '--format': '{% $format %}',
      '--unit': UNIT_ARG,
      '--run': '{% $run %}',
      '--skip_detect': '{% $skipDetect %}',
      ...extra,
    } });
    run.addRetry(GLUE_BUSY_RETRY);
    return run;
  }

  private readSummary(props: IngestWorkflowProps): tasks.CallAwsService {
    return tasks.CallAwsService.jsonata(this, 'ReadSummary', {
      service: 's3',
      action: 'getObject',
      iamResources: [props.artifacts.arnForObjects(`${SUMMARY_PREFIX}*`)],
      iamAction: 's3:GetObject',
      parameters: {
        Bucket: props.artifacts.bucketName,
        Key: "{% 'ingest/' & $id & '/' & $string($version) & '/summary.json' %}",
      },
      assign: { summary: '{% $parse($states.result.Body) %}' },
    });
  }
}

function buildSchemasUri(artifacts: s3.IBucket): string {
  return `{% 's3://${artifacts.bucketName}/ingest/' & $id & '/' & $string($version) & '/schemas.json' %}`;
}

/** ceilingReason names both numbers when the estimate is above the state machine's fixed ceiling. */
export function ceilingReason(config: StageConfig): string {
  return `{% 'the ingest and profile may take ' & $string($ceil(($size.ingestMinutes + $size.profileMinutes) / 60)) & ' hours with their timeouts, above the stage ceiling ingest.maxHours of ${config.ingest.maxHours} hours' %}`;
}

function buildSummaryUri(artifacts: s3.IBucket): string {
  return `{% 's3://${artifacts.bucketName}/ingest/' & $id & '/' & $string($version) & '/summary.json' %}`;
}
