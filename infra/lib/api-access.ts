import { slotRunArn } from './slot-states';
import { RECIPE_FLOWS, armSecretArn, recipeMachineArn } from './recipe-states';
import { recipeEventsArn } from './recipe-events';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as s3 from 'aws-cdk-lib/aws-s3';
import { anomalyJobName } from './anomaly-job';
import { checksMachineArn } from './checks-workflow';
import { copierName, importMachineArn } from './import-workflow';
import { logrunMachineArn } from './logs-workflow';
import { REPLAY_PREFIX, UPLOADS_PREFIX, brainJobName, busName, checksJobName, cubeJobName, finderJobName, monitorJobName, rollupJobName, scoreJobName, statusJobName } from './ingest-jobs';
import { StageConfig } from './stage-config';

export interface ApiAccessProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  landing: s3.IBucket;
  artifacts: s3.IBucket;
  workgroup: string;
  tableCatalog: string;
  tableBucketArn: string;
}

function buildArn(config: StageConfig, service: string, resource: string): string {
  return `arn:aws:${service}:${config.region}:${config.account}:${resource}`;
}

export function buildQueryStatements(props: ApiAccessProps): iam.PolicyStatement[] {
  const arn = (service: string, resource: string) => buildArn(props.config, service, resource);
  return [
    new iam.PolicyStatement({
      actions: ['athena:StartQueryExecution', 'athena:GetQueryExecution', 'athena:GetQueryResults'],
      resources: [arn('athena', `workgroup/${props.workgroup}`)],
    }),
    new iam.PolicyStatement({
      actions: ['s3:GetObject', 's3:PutObject', 's3:GetBucketLocation', 's3:ListBucket'],
      resources: [props.artifacts.bucketArn, props.artifacts.arnForObjects('athena/*')],
    }),
    new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [props.artifacts.arnForObjects(`${REPLAY_PREFIX}*`)] }),
    new iam.PolicyStatement({
      actions: ['glue:GetCatalog', 'glue:GetDatabase', 'glue:GetTable'],
      resources: [
        arn('glue', 'catalog'),
        arn('glue', `catalog/${props.tableCatalog.split('/')[0]}`),
        arn('glue', `catalog/${props.tableCatalog}`),
        arn('glue', `database/${props.tableCatalog}/*`),
        arn('glue', `table/${props.tableCatalog}/*`),
      ],
    }),
    new iam.PolicyStatement({ actions: ['lakeformation:GetDataAccess'], resources: ['*'] }),
    new iam.PolicyStatement({
      actions: ['s3tables:GetTable', 's3tables:GetTableMetadataLocation', 's3tables:GetTableData'],
      resources: [`${props.tableBucketArn}/table/*`],
    }),
    new iam.PolicyStatement({ actions: ['s3tables:GetTableBucket', 's3tables:GetNamespace'], resources: [props.tableBucketArn] }),
  ];
}

function buildKeyStatement(props: ApiAccessProps): iam.PolicyStatement {
  return new iam.PolicyStatement({
    actions: ['kms:Decrypt', 'kms:Encrypt', 'kms:GenerateDataKey'],
    resources: [props.key.keyArn],
  });
}

export interface RunAccessProps extends ApiAccessProps {
  bus: events.IEventBus;
  runMachineArn: string;
  userPoolArn: string;
  answerKeyArn: string;
  resultsStreamArn: string;
}

export function programSecretArn(config: StageConfig): string {
  return buildArn(config, 'secretsmanager', `secret:ceap/${config.stage}/program/*`);
}

export function datasetOwnerSecretArn(config: StageConfig): string {
  return buildArn(config, 'secretsmanager', `secret:ceap/${config.stage}/dataset/*`);
}

export const NEED_REQUESTS_PREFIX = 'handoff/needs/';
export const PINS_PREFIX = 'pins/';

const forecastJobName = (config: StageConfig) => finderJobName(config, 'find-forecast');

export function buildConnectStatements(props: RunAccessProps): iam.PolicyStatement[] {
  const arn = (service: string, resource: string) => buildArn(props.config, service, resource);
  return [
    new iam.PolicyStatement({
      actions: ['secretsmanager:CreateSecret', 'secretsmanager:PutSecretValue', 'secretsmanager:GetSecretValue'],
      resources: [programSecretArn(props.config), datasetOwnerSecretArn(props.config)],
    }),
    new iam.PolicyStatement({ actions: ['s3:PutObject'], resources: [props.artifacts.arnForObjects(`${NEED_REQUESTS_PREFIX}*`)] }),
    new iam.PolicyStatement({ actions: ['s3:PutObject', 's3:GetObject'], resources: [props.artifacts.arnForObjects(`${PINS_PREFIX}*`)] }),
    new iam.PolicyStatement({ actions: ['cognito-idp:AdminGetUser'], resources: [props.userPoolArn] }),
    new iam.PolicyStatement({ actions: ['ses:GetEmailIdentity'], resources: [arn('ses', 'identity/*')] }),
    new iam.PolicyStatement({ actions: ['sns:GetTopicAttributes'], resources: [arn('sns', '*')] }),
    new iam.PolicyStatement({ actions: ['secretsmanager:GetSecretValue'], resources: [props.answerKeyArn] }),
    new iam.PolicyStatement({ actions: ['firehose:PutRecordBatch'], resources: [props.resultsStreamArn] }),
    new iam.PolicyStatement({ actions: ['glue:GetJob', 'glue:GetJobRun', 'glue:GetJobRuns'], resources: [arn('glue', `job/ceap-${props.config.stage}-*`)] }),
    new iam.PolicyStatement({
      actions: ['glue:StartJobRun'],
      resources: [checksJobName, anomalyJobName, rollupJobName, statusJobName, brainJobName, monitorJobName, scoreJobName, cubeJobName, forecastJobName].map((name) => arn('glue', `job/${name(props.config)}`)),
    }),
    ...buildSmokeStatements(props),
  ];
}

export const SMOKE_WEBHOOKS_PREFIX = 'smoke/webhooks/';

export function buildSmokeStatements(props: RunAccessProps): iam.PolicyStatement[] {
  if (props.config.stage === 'prod') {
    return [];
  }
  return [new iam.PolicyStatement({ actions: ['s3:PutObject'], resources: [props.artifacts.arnForObjects(`${SMOKE_WEBHOOKS_PREFIX}*`)] })];
}

export const ORG_DELETE_KEYS = ['UNIT#*', 'MEMBER#*', 'GRANT#*'];

/** API_DELETE_KEYS are the other leading keys the API deletes under; MODEL#* lets a retire (accept model 0) drop a model's CHAMPION item. */
export const API_DELETE_KEYS = ['CONNECTOR#*', 'PROGRAM#*', 'MODEL#*'];

export function buildOrgStatements(props: ApiAccessProps): iam.PolicyStatement[] {
  return [
    new iam.PolicyStatement({ actions: ['dynamodb:Query'], resources: [`${props.table.tableArn}/index/gsi2`] }),
    new iam.PolicyStatement({ actions: ['dynamodb:ConditionCheckItem', 'dynamodb:BatchGetItem'], resources: [props.table.tableArn] }),
    new iam.PolicyStatement({
      actions: ['dynamodb:DeleteItem'],
      resources: [props.table.tableArn],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ORG_DELETE_KEYS } },
    }),
  ];
}

export function buildApiStatements(props: RunAccessProps): iam.PolicyStatement[] {
  return [
    new iam.PolicyStatement({
      actions: ['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:PutItem', 'dynamodb:UpdateItem'],
      resources: [props.table.tableArn],
    }),
    new iam.PolicyStatement({ actions: ['dynamodb:Query'], resources: [`${props.table.tableArn}/index/gsi1`] }),
    ...buildOrgStatements(props),
    new iam.PolicyStatement({
      actions: ['dynamodb:DeleteItem'],
      resources: [props.table.tableArn],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': [`INSTALL#${props.config.stage}`, ...API_DELETE_KEYS] } },
    }),
    new iam.PolicyStatement({ actions: ['states:StartExecution'], resources: [props.runMachineArn] }),
    new iam.PolicyStatement({ actions: ['states:StartExecution', 'states:ListExecutions'], resources: [buildTrainArn(props.config)] }),
    new iam.PolicyStatement({ actions: ['states:StartExecution'], resources: [brainLearnArn(props.config), outcomeScoreArn(props.config), slotRunArn(props.config)] }),
    new iam.PolicyStatement({ actions: ['states:StartExecution'], resources: RECIPE_FLOWS.map((f) => recipeMachineArn(props.config, f)) }),
    new iam.PolicyStatement({ actions: ['lambda:InvokeFunction'], resources: [recipeEventsArn(props.config)] }),
    new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [props.artifacts.arnForObjects('executions/*')] }),
    new iam.PolicyStatement({ actions: ['s3:PutObject'], resources: [props.artifacts.arnForObjects('recipes/*')] }),
    new iam.PolicyStatement({ effect: iam.Effect.DENY, actions: ['secretsmanager:GetSecretValue'], resources: [armSecretArn(props.config)] }),
    new iam.PolicyStatement({ actions: ['events:PutEvents'], resources: [props.bus.eventBusArn] }),
    buildKeyStatement(props),
    new iam.PolicyStatement({
      actions: ['s3:PutObject', 's3:AbortMultipartUpload', 's3:ListMultipartUploadParts'],
      resources: [props.landing.arnForObjects(`${UPLOADS_PREFIX}*`)],
    }),
    new iam.PolicyStatement({ actions: ['bedrock:InvokeModel'], resources: [buildModelArn(props.config), buildModelArn(props.config, EMBEDDING_MODEL), buildModelArn(props.config, BRIEF_MODEL)] }),
    ...buildQueryStatements(props),
    ...buildConnectStatements(props),
    ...buildFlowReadStatements(props.config),
  ];
}

// buildFlowReadStatements lets the API read the stage's machines, schedules, rules and four Glue jobs for the drawn
// flows. Every action reads; the MCP role gets none of them.
export function buildFlowReadStatements(config: StageConfig): iam.PolicyStatement[] {
  const prefix = `ceap-${config.stage}-`;
  const arn = (service: string, resource: string) => `arn:aws:${service}:${config.region}:${config.account}:${resource}`;
  return [
    new iam.PolicyStatement({ actions: ['states:DescribeStateMachine', 'states:ListExecutions'], resources: [arn('states', `stateMachine:${prefix}*`)] }),
    new iam.PolicyStatement({ actions: ['states:DescribeExecution', 'states:GetExecutionHistory'], resources: [arn('states', `execution:${prefix}*:*`)] }),
    new iam.PolicyStatement({ actions: ['scheduler:GetSchedule'], resources: [arn('scheduler', `schedule/default/${prefix}*`)] }),
    new iam.PolicyStatement({ actions: ['events:DescribeRule'], resources: [arn('events', `rule/${prefix}*`), arn('events', `rule/${busName(config)}/${prefix}*`)] }),
    new iam.PolicyStatement({ actions: ['glue:GetJobRuns'], resources: [statusJobName, monitorJobName, brainJobName, scoreJobName].map((j) => arn('glue', `job/${j(config)}`)) }),
  ];
}

export interface McpAccessProps extends ApiAccessProps {
  bus: events.IEventBus;
  runMachineArn: string;
}

export function buildMcpStatements(props: McpAccessProps): iam.PolicyStatement[] {
  return [
    new iam.PolicyStatement({ actions: ['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:PutItem', 'dynamodb:UpdateItem'], resources: [props.table.tableArn] }),
    new iam.PolicyStatement({ actions: ['dynamodb:Query'], resources: [`${props.table.tableArn}/index/gsi1`] }),
    new iam.PolicyStatement({ actions: ['dynamodb:Query'], resources: [`${props.table.tableArn}/index/gsi2`] }),
    new iam.PolicyStatement({ actions: ['dynamodb:BatchGetItem'], resources: [props.table.tableArn] }),
    new iam.PolicyStatement({ actions: ['states:StartExecution'], resources: [props.runMachineArn] }),
    new iam.PolicyStatement({ actions: ['events:PutEvents'], resources: [props.bus.eventBusArn] }),
    buildKeyStatement(props),
    new iam.PolicyStatement({ actions: ['bedrock:InvokeModel'], resources: [buildModelArn(props.config)] }),
    ...buildQueryStatements(props),
  ];
}

export function brainLearnArn(config: StageConfig): string {
  return `arn:aws:states:${config.region}:${config.account}:stateMachine:ceap-${config.stage}-brainlearn`;
}

export function outcomeScoreArn(config: StageConfig): string {
  return `arn:aws:states:${config.region}:${config.account}:stateMachine:ceap-${config.stage}-outcomescore`;
}

export function buildTrainArn(config: StageConfig): string {
  return `arn:aws:states:${config.region}:${config.account}:stateMachine:ceap-${config.stage}-train`;
}

/** buildImportApiStatements lets the API queue checks, start imports and run the copier's access check. */
export function buildImportApiStatements(config: StageConfig): iam.PolicyStatement[] {
  return [
    new iam.PolicyStatement({ actions: ['states:StartExecution'], resources: [checksMachineArn(config), importMachineArn(config), logrunMachineArn(config)] }),
    new iam.PolicyStatement({ actions: ['lambda:InvokeFunction'], resources: [buildArn(config, 'lambda', `function:${copierName(config)}`)] }),
  ];
}

export const EMBEDDING_MODEL = 'amazon.titan-embed-text-v2:0';
export const BRIEF_MODEL = 'amazon.nova-pro-v1:0';

export function buildModelArn(config: StageConfig, modelId = config.bedrockModelId): string {
  return `arn:aws:bedrock:${config.region}::foundation-model/${modelId}`;
}

export function buildProposerStatements(props: ApiAccessProps): iam.PolicyStatement[] {
  return [
    new iam.PolicyStatement({
      actions: ['dynamodb:GetItem', 'dynamodb:UpdateItem'],
      resources: [props.table.tableArn],
    }),
    new iam.PolicyStatement({
      actions: ['dynamodb:Query'],
      resources: [props.table.tableArn],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['FINDING#*', 'CHECK#*', 'NEED#*'] } },
    }),
    new iam.PolicyStatement({
      actions: ['dynamodb:PutItem'],
      resources: [props.table.tableArn],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['CHECK#*', 'NEED#*'] } },
    }),
    buildKeyStatement(props),
    new iam.PolicyStatement({ actions: ['bedrock:InvokeModel'], resources: [buildModelArn(props.config, props.config.proposerModelId)] }),
    ...buildQueryStatements(props),
  ];
}

export interface ArbiterAccessProps extends ApiAccessProps {
  bus: events.IEventBus;
  actionsStreamArn: string;
  answerKeyArn: string;
}

export const RUNS_PREFIX = 'runs/';

export function buildArbiterStatements(props: ArbiterAccessProps): iam.PolicyStatement[] {
  return [
    new iam.PolicyStatement({ actions: ['s3:PutObject', 's3:GetObject'], resources: [props.artifacts.arnForObjects(`${RUNS_PREFIX}*`)] }),
    new iam.PolicyStatement({
      actions: ['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:UpdateItem'],
      resources: [props.table.tableArn, `${props.table.tableArn}/index/gsi1`],
    }),
    new iam.PolicyStatement({
      actions: ['dynamodb:PutItem', 'dynamodb:BatchGetItem', 'dynamodb:ConditionCheckItem'],
      resources: [props.table.tableArn],
    }),
    new iam.PolicyStatement({ actions: ['secretsmanager:GetSecretValue'], resources: [props.answerKeyArn] }),
    buildKeyStatement(props),
    new iam.PolicyStatement({ actions: ['firehose:PutRecordBatch'], resources: [props.actionsStreamArn] }),
    new iam.PolicyStatement({ actions: ['events:PutEvents'], resources: [props.bus.eventBusArn] }),
    ...buildQueryStatements(props),
  ];
}

export interface ExecutorAccessProps extends ArbiterAccessProps {
  resultsStreamArn: string;
  configSetName: string;
}

function buildSendStatements(props: ExecutorAccessProps): iam.PolicyStatement[] {
  const arn = (service: string, resource: string) => buildArn(props.config, service, resource);
  return [
    new iam.PolicyStatement({
      actions: ['ses:SendEmail'],
      resources: [arn('ses', 'identity/*'), arn('ses', `configuration-set/${props.configSetName}`)],
    }),
    new iam.PolicyStatement({ actions: ['sns:Publish'], resources: ['*'] }),
    new iam.PolicyStatement({
      actions: ['secretsmanager:GetSecretValue'],
      resources: [props.answerKeyArn, programSecretArn(props.config)],
    }),
  ];
}

export function buildExecutorStatements(props: ExecutorAccessProps): iam.PolicyStatement[] {
  return [
    new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [props.artifacts.arnForObjects(`${RUNS_PREFIX}*`)] }),
    new iam.PolicyStatement({ actions: ['s3:PutObject'], resources: [props.artifacts.arnForObjects('handoff/*')] }),
    new iam.PolicyStatement({
      actions: ['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:PutItem', 'dynamodb:UpdateItem'],
      resources: [props.table.tableArn],
    }),
    new iam.PolicyStatement({ actions: ['dynamodb:Query'], resources: [`${props.table.tableArn}/index/gsi1`] }),
    buildKeyStatement(props),
    new iam.PolicyStatement({ actions: ['firehose:PutRecordBatch'], resources: [props.resultsStreamArn, props.actionsStreamArn] }),
    new iam.PolicyStatement({ actions: ['events:PutEvents'], resources: [props.bus.eventBusArn] }),
    ...buildSendStatements(props),
    ...buildQueryStatements(props),
  ];
}
