import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import { Construct } from 'constructs';
import { IMPORTS_PREFIX, ingestRoleName, verifyName } from './ingest-jobs';
import { gateJson, settleJson } from './gate-state';
import { ROOT_UNIT } from './owner-unit';
import { StageConfig } from './stage-config';

const COPY_BATCH = 20;
const VERSION_KEY = "{'pk': {'S': 'DATASET#' & $id}, 'sk': {'S': 'VERSION#' & $formatNumber($version, '000000')}}";
const IMPORT_KEY = "{'pk': {'S': 'DATASET#' & $id}, 'sk': {'S': 'IMPORT#' & $formatNumber($version, '000000')}}";
const PLAN = "'imports/' & $id & '/' & $string($version) & '/_plan/'";
const STATUS = { '#s': 'status' };
export const IMPORT_FAILURE_REASON = [
  "{% ($cause := $exists($states.input.Cause) ? $string($states.input.Cause) : '';",
  " $lambda := $contains($cause, '\"errorMessage\"') ? $parse($cause).errorMessage : '';",
  " $substring($lambda ? $string($lambda) : ($states.input.Error & ($cause = '' ? '' : ': ' & $cause)), 0, 1000)) %}",
].join('');

export function importMachineName(config: StageConfig): string {
  return `ceap-${config.stage}-import`;
}

export function importMachineArn(config: StageConfig): string {
  return `arn:aws:states:${config.region}:${config.account}:stateMachine:${importMachineName(config)}`;
}

export function copierName(config: StageConfig): string {
  return `ceap-${config.stage}-copier`;
}

export function copierRoleArn(config: StageConfig): string {
  return `arn:aws:iam::${config.account}:role/${copierName(config)}`;
}

export function ingestMachineArn(config: StageConfig): string {
  return `arn:aws:states:${config.region}:${config.account}:stateMachine:ceap-${config.stage}-ingest`;
}

export interface CopierAccessProps {
  config: StageConfig;
  key: kms.IKey;
  landing: s3.IBucket;
}

/** buildCopierStatements is every right the copier has: read the listed sources, write landing imports/ only. */
export function buildCopierStatements(props: CopierAccessProps): iam.PolicyStatement[] {
  const { config, landing } = props;
  const read = ['s3:GetObject', 's3:GetObjectVersion', 's3:ListBucket'];
  const out: iam.PolicyStatement[] = [];
  if (config.sourceAccounts.length > 0) {
    out.push(new iam.PolicyStatement({ actions: read, resources: ['*'], conditions: { StringEquals: { 'aws:ResourceAccount': config.sourceAccounts } } }));
    out.push(
      new iam.PolicyStatement({
        actions: ['kms:Decrypt'],
        resources: config.sourceAccounts.map((a) => `arn:aws:kms:*:${a}:key/*`),
        conditions: { StringLike: { 'kms:ViaService': 's3.*.amazonaws.com' } },
      }),
    );
  }
  if (config.openBuckets.length > 0) {
    const arns = config.openBuckets.flatMap((b) => [`arn:aws:s3:::${b.bucket}`, `arn:aws:s3:::${b.bucket}/*`]);
    out.push(new iam.PolicyStatement({ actions: read, resources: arns }));
  }
  out.push(
    new iam.PolicyStatement({
      actions: ['s3:PutObject', 's3:AbortMultipartUpload', 's3:ListMultipartUploadParts'],
      resources: [landing.arnForObjects(`${IMPORTS_PREFIX}*`)],
    }),
    new iam.PolicyStatement({ actions: ['s3:ListBucket'], resources: [landing.bucketArn], conditions: { StringLike: { 's3:prefix': [`${IMPORTS_PREFIX}*`] } } }),
    new iam.PolicyStatement({ actions: ['s3:ListBucketMultipartUploads'], resources: [landing.bucketArn] }),
    new iam.PolicyStatement({
      actions: ['kms:GenerateDataKey', 'kms:Decrypt'],
      resources: [props.key.keyArn],
      conditions: { StringEquals: { 'kms:EncryptionContext:aws:s3:arn': landing.bucketArn } },
    }),
  );
  return out;
}

export interface ImportWorkflowProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  landing: s3.IBucket;
  copierCode: lambda.Code;
  removalPolicy: RemovalPolicy;
  gate: lambda.IFunction;
}

/** ImportWorkflow lists a source into a plan and an estimate, then copies it server side and starts the ingest. */
export class ImportWorkflow extends Construct {
  readonly copier: lambda.Function;
  readonly verify: lambda.Function;
  readonly stateMachine: sfn.StateMachine;

  constructor(scope: Construct, id: string, props: ImportWorkflowProps) {
    super(scope, id);
    const { config } = props;
    this.copier = this.createCopier(props);
    this.verify = this.createVerify(props);
    const logGroup = new logs.LogGroup(this, 'Logs', {
      logGroupName: `/aws/vendedlogs/states/${importMachineName(config)}`,
      retention: logs.RetentionDays.ONE_MONTH,
      removalPolicy: props.removalPolicy,
    });
    this.stateMachine = new sfn.StateMachine(this, 'StateMachine', {
      stateMachineName: importMachineName(config),
      definitionBody: sfn.DefinitionBody.fromString(JSON.stringify(buildImportDefinition(config, props, { copier: this.copier.functionArn, gate: props.gate.functionArn, verify: this.verify.functionArn }))),
      timeout: Duration.hours(12),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
    this.grantMachine(props);
    Validations.of(this.stateMachine.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'The plan read is limited to the imports/ prefix, the child executions of the map are this machine only, and X-Ray and log delivery need *.',
    });
  }

  // createVerify runs the SHA-256 check of a URL import as the ingest role, because only that role reads landed bytes.
  private createVerify(props: ImportWorkflowProps): lambda.Function {
    const name = verifyName(props.config);
    const logGroup = new logs.LogGroup(this, 'VerifyLogs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    return new lambda.Function(this, 'Verify', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      handler: 'bootstrap',
      code: props.copierCode,
      role: iam.Role.fromRoleName(this, 'IngestRole', ingestRoleName(props.config), { mutable: false }),
      memorySize: 1024,
      timeout: Duration.seconds(900),
      logGroup,
      tracing: lambda.Tracing.ACTIVE,
      environment: { CEAP_LANDING_BUCKET: props.landing.bucketName, CEAP_ACCOUNT: props.config.account, CEAP_GLUE_RATES: glueRates(props.config) },
    });
  }

  private createCopier(props: ImportWorkflowProps): lambda.Function {
    const { config } = props;
    const name = copierName(config);
    const logGroup = new logs.LogGroup(this, 'CopierLogs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    const role = new iam.Role(this, 'CopierRole', { roleName: name, assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    buildCopierStatements(props).forEach((st) => role.addToPolicy(st));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [`${logGroup.logGroupArn}:*`] }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['xray:PutTraceSegments', 'xray:PutTelemetryRecords'], resources: ['*'] }));
    Validations.of(role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'Source reads are bounded by aws:ResourceAccount to the listed accounts or by open bucket ARN; landing rights stop at imports/; X-Ray needs *.',
    });
    return new lambda.Function(this, 'Copier', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      tracing: lambda.Tracing.ACTIVE,
      handler: 'bootstrap',
      code: props.copierCode,
      memorySize: 1024,
      timeout: Duration.minutes(15),
      role,
      logGroup,
      environment: {
        CEAP_LANDING_BUCKET: props.landing.bucketName,
        CEAP_ACCOUNT: config.account,
        CEAP_IMPORT_MAX_OBJECTS: String(config.imports.maxObjects),
      },
    });
  }

  private grantMachine(props: ImportWorkflowProps): void {
    const role = this.stateMachine.role;
    this.copier.grantInvoke(role);
    this.verify.grantInvoke(role);
    props.gate.grantInvoke(role);
    role.addToPrincipalPolicy(new iam.PolicyStatement({ actions: ['dynamodb:UpdateItem', 'dynamodb:GetItem'], resources: [props.table.tableArn] }));
    role.addToPrincipalPolicy(new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [props.landing.arnForObjects(`${IMPORTS_PREFIX}*/_plan/*`)] }));
    role.addToPrincipalPolicy(new iam.PolicyStatement({ actions: ['states:StartExecution'], resources: [ingestMachineArn(props.config), importMachineArn(props.config)] }));
    role.addToPrincipalPolicy(
      new iam.PolicyStatement({
        actions: ['states:DescribeExecution', 'states:StopExecution'],
        resources: [`arn:aws:states:${props.config.region}:${props.config.account}:execution:${importMachineName(props.config)}/*`],
      }),
    );
    props.key.grantDecrypt(role);
  }
}

type State = Record<string, unknown>;

interface Update {
  key: string;
  update: string;
  values: Record<string, unknown>;
  names?: Record<string, string>;
  condition?: string;
}

function updateItem(table: dynamodb.ITableV2, u: Update, next: string): State {
  return {
    Type: 'Task',
    Resource: 'arn:aws:states:::dynamodb:updateItem',
    Arguments: {
      TableName: table.tableName,
      Key: `{% ${u.key} %}`,
      UpdateExpression: u.update,
      ConditionExpression: u.condition ?? 'attribute_exists(pk)',
      ...(u.names ? { ExpressionAttributeNames: u.names } : {}),
      ExpressionAttributeValues: u.values,
    },
    Output: '{% $states.input %}',
    Next: next,
  };
}

function invokeCopier(copier: string, payload: string, next: string | undefined, retries: State[]): State {
  return {
    Type: 'Task',
    Resource: 'arn:aws:states:::lambda:invoke',
    Arguments: { FunctionName: copier, Payload: payload },
    Output: '{% $states.result.Payload %}',
    Retry: retries,
    ...(next ? { Next: next } : { End: true }),
  };
}

const RETRY_COPY: State[] = [
  { ErrorEquals: ['SourceChanged'], MaxAttempts: 0 },
  { ErrorEquals: ['States.ALL'], IntervalSeconds: 5, BackoffRate: 2, MaxAttempts: 3, JitterStrategy: 'FULL' },
];

function copyMap(config: StageConfig, landing: s3.IBucket, copier: string, file: string, batched: boolean, next: string): State {
  const child = batched
    ? "{% {'op': 'copy', 'source': $states.input.BatchInput.source, 'items': $states.input.Items} %}"
    : "{% {'op': 'complete', 'source': {}, 'complete': $states.input} %}";
  return {
    Type: 'Map',
    ItemReader: { Resource: 'arn:aws:states:::s3:getObject', ReaderConfig: { InputType: 'JSON' }, Arguments: { Bucket: landing.bucketName, Key: `{% ${PLAN} & '${file}' %}` } },
    ...(batched ? { ItemBatcher: { MaxItemsPerBatch: COPY_BATCH, BatchInput: { source: '{% $source %}' } } } : {}),
    MaxConcurrency: config.imports.copyConcurrency,
    ToleratedFailureCount: 0,
    ItemProcessor: {
      ProcessorConfig: { Mode: 'DISTRIBUTED', ExecutionType: 'STANDARD' },
      StartAt: batched ? 'CopyBatch' : 'CompleteUpload',
      States: { [batched ? 'CopyBatch' : 'CompleteUpload']: invokeCopier(copier, child, undefined, RETRY_COPY) },
    },
    Output: '{% $states.input %}',
    Catch: [{ ErrorEquals: ['States.ALL'], Next: 'AbortUploads', Output: '{% $states.errorOutput %}' }],
    Next: next,
  };
}

const NOW = '{% $states.context.State.EnteredTime %}';
const FLOW_START = '{% $states.context.Execution.StartTime %}';
const failTo = (next: string) => [{ ErrorEquals: ['States.ALL'], Next: next, Output: '{% $states.errorOutput %}' }];

function listStates(table: dynamodb.ITableV2, copier: string): Record<string, State> {
  const list = "{% {'op': 'list', 'source': $source, 'dataset': $id, 'version': $version} %}";
  const estimated = { ':s': { S: 'ESTIMATED' }, ':f': { S: '{% $listing.format %}' }, ':t': { S: NOW } };
  return {
    ListSource: {
      ...invokeCopier(copier, list, 'RecordEstimate', [{ ErrorEquals: ['Lambda.TooManyRequestsException', 'Lambda.ServiceException'], IntervalSeconds: 5, BackoffRate: 2, MaxAttempts: 3 }]),
      Assign: { listing: '{% $states.result.Payload.listing %}' },
      Catch: failTo('RecordFailure'),
    },
    RecordEstimate: {
      ...updateItem(table, { key: IMPORT_KEY, update: 'SET estimate = :e', values: { ':e': { S: '{% $string($listing.estimate) %}' } } }, 'MarkEstimated'),
      Catch: failTo('RecordFailure'),
    },
    MarkEstimated: {
      ...updateItem(table, { key: VERSION_KEY, update: 'SET #s = :s, #f = :f, updatedAt = :t', names: { '#s': 'status', '#f': 'format' }, values: estimated }, 'Estimated'),
      Catch: failTo('RecordFailure'),
    },
    Estimated: { Type: 'Succeed' },
  };
}

function getItem(table: dynamodb.ITableV2, key: string, assign: Record<string, string>, next: string): State {
  return {
    Type: 'Task',
    Resource: 'arn:aws:states:::dynamodb:getItem',
    Arguments: { TableName: table.tableName, Key: `{% ${key} %}`, ConsistentRead: true },
    Assign: assign,
    Output: '{% $states.input %}',
    Catch: failTo('RecordFailure'),
    Next: next,
  };
}

const OWNER_KEY = "{'pk': {'S': 'DATASET#' & $id}, 'sk': {'S': 'OWNER'}}";
const VERSION_RECORD = { pk: "'DATASET#' & $id", sk: "'VERSION#' & $formatNumber($version, '000000')" };
export const COPY_TIMEOUT_MINUTES = 12 * 60;

function gateCopyStates(table: dynamodb.ITableV2, gate: string): Record<string, State> {
  return {
    ReadOwnerUnit: getItem(table, OWNER_KEY, { unit: `{% $exists($states.result.Item.unit) ? $states.result.Item.unit.S : '${ROOT_UNIT}' %}` }, 'ReadCopyEstimate'),
    ReadCopyEstimate: getItem(table, IMPORT_KEY, { copyUsd: '{% $max([$parse($states.result.Item.estimate.S).usd, 0.0001]) %}' }, 'GateCopy'),
    GateCopy: gateJson(gate, { step: 'copy', timeoutMinutes: COPY_TIMEOUT_MINUTES, usd: '{% $copyUsd %}', record: VERSION_RECORD }, 'Copy', 'RecordFailure'),
  };
}

function copyStates(config: StageConfig, table: dynamodb.ITableV2, landing: s3.IBucket, fns: { copier: string; gate: string; verify: string }): Record<string, State> {
  const { copier, gate, verify } = fns;
  const copying = { ':s': { S: 'COPYING' }, ':t': { S: NOW }, ':e': { S: 'ESTIMATED' }, ':fs': { S: FLOW_START } };
  const uri = `'s3://${landing.bucketName}/imports/' & $id & '/' & $string($version) & '/data/'`;
  return {
    MarkCopying: {
      ...updateItem(table, { key: VERSION_KEY, update: 'SET #s = :s, updatedAt = :t, flowStartedAt = if_not_exists(flowStartedAt, :fs)', names: STATUS, values: copying, condition: '#s = :e' }, 'ReadOwnerUnit'),
      Catch: [{ ErrorEquals: ['DynamoDb.ConditionalCheckFailedException'], Next: 'NotEstimated' }, ...failTo('RecordFailure')],
    },
    NotEstimated: { Type: 'Fail', Error: 'NotEstimated' },
    ...gateCopyStates(table, gate),
    Copy: copyMap(config, landing, copier, 'items.json', true, 'Complete'),
    Complete: copyMap(config, landing, copier, 'completes.json', false, 'SettleCopy'),
    SettleCopy: settleJson(gate, 'copy', '{% $copyUsd %}', 'PickVerify', VERSION_RECORD),
    PickVerify: { Type: 'Choice', Choices: [{ Condition: "{% $exists($source.sha256) and $source.sha256 != '' %}", Next: 'VerifyChecksum' }], Default: 'StartIngest' },
    VerifyChecksum: {
      ...invokeCopier(verify, "{% {'op': 'verify', 'dataset': $id, 'version': $version, 'sha256': $source.sha256} %}", 'StartIngest', [{ ErrorEquals: ['Lambda.TooManyRequestsException', 'Lambda.ServiceException'], IntervalSeconds: 5, BackoffRate: 2, MaxAttempts: 3 }]),
      Output: '{% $states.input %}',
      Catch: failTo('RecordFailure'),
    },
    StartIngest: {
      Type: 'Task',
      Resource: 'arn:aws:states:::states:startExecution',
      Arguments: { StateMachineArn: ingestMachineArn(config), Input: `{% {'import': {'id': $id, 'version': $version, 'sourceUri': ${uri}}} %}` },
      Catch: failTo('AbortUploads'),
      End: true,
    },
  };
}

function failStates(table: dynamodb.ITableV2, copier: string): Record<string, State> {
  const failed = { ':s': { S: 'FAILED' }, ':r': { S: IMPORT_FAILURE_REASON }, ':t': { S: NOW } };
  return {
    AbortUploads: {
      ...invokeCopier(copier, "{% {'op': 'abort', 'dataset': $id, 'version': $version} %}", 'RecordFailure', []),
      Output: '{% $states.input %}',
      Catch: [{ ErrorEquals: ['States.ALL'], Next: 'RecordFailure', Output: '{% $states.input %}' }],
    },
    RecordFailure: updateItem(table, { key: VERSION_KEY, update: 'SET #s = :s, reason = :r, updatedAt = :t', names: STATUS, values: failed }, 'ImportFailed'),
    ImportFailed: { Type: 'Fail', Error: 'ImportFailed' },
  };
}

/** glueRates are the rows per worker-second the verify Lambda sizes ingest and profile runs with. */
export function glueRates(config: StageConfig): string {
  const g = config.glue;
  return JSON.stringify({ parquet: g.parquetRowsPerWorkerSecond, csv: g.csvRowsPerWorkerSecond, table: g.tableRowsPerWorkerSecond, targetHours: g.targetHours, maxWorkers: g.maxWorkers });
}

/** buildImportDefinition writes the import state machine in JSONata: list and estimate, or copy, complete and hand off. */
export function buildImportDefinition(config: StageConfig, props: { table: dynamodb.ITableV2; landing: s3.IBucket }, fns: { copier: string; gate: string; verify: string }): State {
  const { copier } = fns;
  const entry: Record<string, State> = {
    ReadInput: {
      Type: 'Pass',
      Assign: { id: '{% $states.input.id %}', version: '{% $states.input.version %}', source: '{% $states.input.source %}' },
      Output: '{% $states.input %}',
      Next: 'PickMode',
    },
    PickMode: { Type: 'Choice', Choices: [{ Condition: "{% $states.input.mode = 'copy' %}", Next: 'MarkCopying' }], Default: 'ListSource' },
  };
  return {
    QueryLanguage: 'JSONata',
    StartAt: 'ReadInput',
    States: { ...entry, ...listStates(props.table, copier), ...copyStates(config, props.table, props.landing, fns), ...failStates(props.table, copier) },
  };
}
