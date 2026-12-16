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
import { NAMESPACE } from './data-stack';
import { GLUE_TIMEOUT_MINUTES, GLUE_WORKERS, SUMMARY_PREFIX, UPLOADS_PREFIX, checksJobName } from './ingest-jobs';
import { gateState, gatedArgs } from './gate-state';
import { StageConfig } from './stage-config';


const ITEM_KEY =
  "{% {'pk': {'S': 'DATASET#' & $id}, 'sk': {'S': 'VERSION#' & $formatNumber($version, '000000')}} %}";
const READY_COUNTS = {
  rowCount: { N: '{% $string($summary.rowCount) %}' },
  columnCount: { N: '{% $string($summary.columnCount) %}' },
};
const NOW = '{% $states.context.State.EnteredTime %}';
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
      timeout: Duration.minutes(80),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
    props.key.grantEncryptDecrypt(this.stateMachine);
    Validations.of(this.stateMachine.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason:
        'CDK grants KMS key actions with wildcards on the stage key only, X-Ray and log delivery need *, the summary read is limited to the ingest/ prefix, and the proposer invoke covers its versions.',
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
  }

  private buildDefinition(props: IngestWorkflowProps): sfn.IChainable {
    const ready = new sfn.Succeed(this, 'Ready');
    const anomaly = this.runGlueStep(props, anomalyJobName(props.config), 'RunAnomaly', 'AnomalyFailed', 'the anomaly check', this.mineQuestions(props, this.refreshHome(props, ready)));
    const checks = this.runGlueStep(props, checksJobName(props.config), 'RunChecks', 'ChecksFailed', 'the checks', anomaly);
    const failed = this.markStatus(props, 'RecordFailure', 'FAILED', { reason: FAILURE_REASON });
    failed.next(sfn.Fail.jsonata(this, 'IngestFailed', { error: 'IngestFailed', cause: '{% $states.input.Error %}' }));
    const catchInto = (task: sfn.TaskStateBase): sfn.TaskStateBase =>
      task.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    const ingesting = this.markStatus(props, 'MarkIngesting', 'INGESTING', {}, '#s IN (:pending, :copying)');
    ingesting.addCatch(sfn.Fail.jsonata(this, 'NotPending', { error: 'NotPending' }), {
      errors: ['DynamoDb.ConditionalCheckFailedException'],
    });
    const propose = this.proposeSchema(props, checks);
    propose.next(checks);
    const owner = readOwnerUnit(this, 'ReadOwnerUnit', props.table.tableName, props.table.tableArn, "'DATASET#' & $id");
    const pick = sfn.Choice.jsonata(this, 'PickInput')
      .when(sfn.Condition.jsonata('{% $exists($states.input.import) %}'), this.parseImport().next(owner))
      .otherwise(this.parseUpload().next(owner));
    owner.next(ingesting)
      .next(catchInto(this.gateJob(props, 'Ingest', props.ingestJobName, 'ingest')))
      .next(catchInto(this.runJob(props.ingestJobName, 'RunIngest', gatedArgs('ingest', VERSION_RECORD))))
      .next(catchInto(this.markStatus(props, 'MarkProfiling', 'PROFILING', {})))
      .next(catchInto(this.gateJob(props, 'Profile', props.profileJobName, 'profile')))
      .next(catchInto(this.runJob(props.profileJobName, 'RunProfile', { '--summary_uri': buildSummaryUri(props.artifacts), ...gatedArgs('profile', VERSION_RECORD) })))
      .next(catchInto(this.readSummary(props)))
      .next(catchInto(this.keepSnapshots(props)))
      .next(catchInto(this.markStatus(props, 'MarkReady', 'READY', READY_COUNTS)))
      .next(this.sendReady(props, propose));
    return pick;
  }

  private gateJob(props: IngestWorkflowProps, id: string, job: string, step: string): tasks.LambdaInvoke {
    return gateState(this, id, props.gate, { step, job, workers: GLUE_WORKERS, timeoutMinutes: GLUE_TIMEOUT_MINUTES, record: VERSION_RECORD });
  }

  private runGlueStep(props: IngestWorkflowProps, job: string, id: string, failedId: string, step: string, next: sfn.IChainable): sfn.TaskStateBase {
    const cost = id.replace(/^Run/, '').toLowerCase();
    const checks = tasks.GlueStartJobRun.jsonata(this, id, {
      glueJobName: job,
      integrationPattern: sfn.IntegrationPattern.RUN_JOB,
      workerConfiguration: { workerTypeV2: tasks.WorkerTypeV2.G_1X, numberOfWorkers: GLUE_WORKERS },
      taskTimeout: sfn.Timeout.duration(Duration.minutes(GLUE_TIMEOUT_MINUTES)),
      arguments: sfn.TaskInput.fromObject({ '--dataset_id': '{% $id %}', '--dataset_version': '{% $string($version) %}', '--unit': UNIT_ARG, ...gatedArgs(cost, VERSION_RECORD) }),
    });
    checks.addRetry(GLUE_BUSY_RETRY);
    const failed = recordChecksSkipped(this, failedId, props.table, step);
    failed.next(next);
    checks.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    checks.next(next);
    const gate = this.gateJob(props, id.replace(/^Run/, ''), job, cost);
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

  private parseImport(): sfn.Pass {
    return sfn.Pass.jsonata(this, 'ParseImport', {
      assign: {
        id: '{% $states.input.import.id %}',
        version: '{% $number($states.input.import.version) %}',
        sourceUri: '{% $states.input.import.sourceUri %}',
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
      },
    });
  }

  private markStatus(
    props: IngestWorkflowProps,
    id: string,
    status: string,
    extra: Record<string, unknown>,
    condition?: string,
  ): sfn.TaskStateBase {
    const values: Record<string, unknown> = { ':s': { S: status }, ':t': { S: NOW } };
    let update = 'SET #s = :s, updatedAt = :t';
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

  private runJob(jobName: string, id: string, extra: Record<string, string>): tasks.GlueStartJobRun {
    const run = tasks.GlueStartJobRun.jsonata(this, id, {
      glueJobName: jobName,
      integrationPattern: sfn.IntegrationPattern.RUN_JOB,
      workerConfiguration: { workerTypeV2: tasks.WorkerTypeV2.G_1X, numberOfWorkers: GLUE_WORKERS },
      taskTimeout: sfn.Timeout.duration(Duration.minutes(GLUE_TIMEOUT_MINUTES)),
      arguments: sfn.TaskInput.fromObject({
        '--dataset_id': '{% $id %}',
        '--dataset_version': '{% $string($version) %}',
        '--source_uri': '{% $sourceUri %}',
        '--format': '{% $format %}',
        '--unit': UNIT_ARG,
        ...extra,
      }),
    });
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

function buildSummaryUri(artifacts: s3.IBucket): string {
  return `{% 's3://${artifacts.bucketName}/ingest/' & $id & '/' & $string($version) & '/summary.json' %}`;
}
