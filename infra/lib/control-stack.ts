import { buildBlockAppApiStatements } from './block-app';
import { buildEndpointCallStatements } from './app-roles';
import { slotRunArn } from './slot-states';
import { RECIPE_FLOWS, recipeMachineArn } from './recipe-states';
import { recipeEventsName } from './recipe-events';
import { AuditArchive } from './audit-archive';
import { CfnOutput, Duration, RemovalPolicy, Stack, StackProps, Validations } from 'aws-cdk-lib';
import * as apigw from 'aws-cdk-lib/aws-apigatewayv2';
import { HttpJwtAuthorizer } from 'aws-cdk-lib/aws-apigatewayv2-authorizers';
import { HttpLambdaIntegration } from 'aws-cdk-lib/aws-apigatewayv2-integrations';
import { AccessLogFormat } from 'aws-cdk-lib/aws-apigateway';
import * as cognito from 'aws-cdk-lib/aws-cognito';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import { Construct } from 'constructs';
import { AppTemplates, buildAppApiStatements, buildAppExecutorStatements } from './app-templates';
import { LambdaApp } from './app-stack';
import { AskResources, answerKeyName, listPublicRoutes } from './ask-resources';
import { buildApiStatements, buildImportApiStatements, buildQueryStatements, buildTrainArn, brainLearnArn, outcomeScoreArn, buildModelArn, buildArbiterStatements, buildExecutorStatements, buildMcpStatements, buildProposerStatements } from './api-access';
import { NAMESPACE } from './data-stack';
import { anomalyJobName } from './anomaly-job';
import { pickRemovalPolicy } from './foundation-stack';
import { addBrainSchedule, addUnderstandSchedule } from './brain-schedule';
import { addGlueEndTarget, addOrgDailySchedule } from './org-schedule';
import { checksMachineArn } from './checks-workflow';
import { copierName, copierRoleArn, importMachineArn } from './import-workflow';
import { GateFunction } from './gate-state';
import { HeavyQuery, heavyQueryName } from './heavy-query';
import { UnderstandModels } from './understand-models';
import { CostCheck } from './cost-check';
import { Understanding, ASK_PROFILE, WORDS_PROFILE, buildAskModelStatements } from './understanding';
import { UploadProof } from './upload-proof';
import { DevLogin, hasDevLogin } from './dev-login';
import { brainJobName, busName, checksJobName, cubeJobName, finderJobName, monitorJobName, probeRoleName, rollupJobName, stateTableName, statusJobName } from './ingest-jobs';
import { PushTestTopic } from './push-test-topic';
import { grantLogRuns, logrunMachineArn } from './logs-workflow';
import { IngestWorkflow } from './ingest-workflow';
import { MonitorGate } from './monitor-job';
import { READER_TABLE_PERMISSIONS, grantTables } from './lake-grants';
import { ARBITRATE_TIMEOUT_SECONDS, CHOOSE_TIMEOUT_SECONDS, EXECUTE_TIMEOUT_SECONDS, RunWorkflow } from './run-workflow';
import { Scorer } from './scorer';
import { ProgramSchedules, apiFunctionArn } from './program-schedules';
import { registrySyncArn, registrySyncName } from './registry-sync';
import { endpointsArn, endpointsName } from './endpoints';
import { addReceiptsRule } from './receipts-rule';
import { FixResources } from './fix-resources';
import { addModelListRule } from './model-list';
import { InstallSaga } from './install-saga';
import { OpsDashboard } from './ops-dashboard';
import { WorkQueue, buildQueueSendStatement } from './work-queue';
import { SloAlarms, buildAlarmReadStatement } from './slo-alarms';
import { addShadowRefusalFilter, buildShadowReadStatement } from './shadow-refusals';
import { OpsAgent } from './ops-agent';
import { PersonalReadRole, buildAssumePersonalReadStatement, personalBucketName, personalCatalog, personalReadRoleArn, personalWorkgroupName } from './personal-grants';
import { StageConfig, computeEnv } from './stage-config';
import { buildCors, publishWebConfig } from './web-config';

export const API_TIMEOUT_SECONDS = 90;
export const ANALYST_TIMEOUT_MINUTES = 6;
export const API_MEMORY_MB = 1769;
export const RUN_INDEX = 'gsi1';
export const UNIT_INDEX = 'gsi2';

export const ORG_ROUTES: [string, apigw.HttpMethod][] = [
  ['/org/units', apigw.HttpMethod.GET],
  ['/org/units', apigw.HttpMethod.POST],
  ['/org/units/{id}', apigw.HttpMethod.GET],
  ['/org/units/{id}', apigw.HttpMethod.PUT],
  ['/org/units/{id}', apigw.HttpMethod.DELETE],
  ['/org/units/{id}/move', apigw.HttpMethod.POST],
  ['/org/units/{id}/members', apigw.HttpMethod.GET],
  ['/org/units/{id}/members/{sub}', apigw.HttpMethod.PUT],
  ['/org/units/{id}/members/{sub}', apigw.HttpMethod.DELETE],
  ['/me/units', apigw.HttpMethod.GET],
  ['/org/tree', apigw.HttpMethod.GET],
  ['/objects/{kind}/{id}/owner', apigw.HttpMethod.GET],
  ['/org/enforce', apigw.HttpMethod.GET],
  ['/org/enforce', apigw.HttpMethod.PUT],
  ['/objects/{kind}/{id}/move', apigw.HttpMethod.POST],
  ['/objects/{kind}/{id}/grants', apigw.HttpMethod.GET],
  ['/objects/{kind}/{id}/grants/{unit}', apigw.HttpMethod.PUT],
  ['/objects/{kind}/{id}/grants/{unit}', apigw.HttpMethod.DELETE],
  ['/org/inbox', apigw.HttpMethod.GET],
  ['/org/inbox/{dataset}/{needId}', apigw.HttpMethod.POST],
  ['/org/units/{id}/limits', apigw.HttpMethod.GET],
  ['/org/units/{id}/limits', apigw.HttpMethod.PUT],
  ['/org/units/{id}/channel', apigw.HttpMethod.PUT],
  ['/org/units/{id}/objects', apigw.HttpMethod.GET],
  ['/org/units/{id}/received', apigw.HttpMethod.GET],
];

export const ROUTES: [string, apigw.HttpMethod][] = [
  ['/health', apigw.HttpMethod.GET],
  ['/home', apigw.HttpMethod.GET],
  ['/alarms', apigw.HttpMethod.GET],
  ['/proposals', apigw.HttpMethod.GET],
  ['/proposals/{itemId}/decision', apigw.HttpMethod.POST],
  ['/agent', apigw.HttpMethod.GET],
  ['/agent', apigw.HttpMethod.PUT],
  ['/apps', apigw.HttpMethod.GET],
  ['/apps/{id}', apigw.HttpMethod.GET],
  ['/apps/{id}/install', apigw.HttpMethod.POST],
  ['/apps/{id}/install', apigw.HttpMethod.DELETE],
  ['/apps/{id}/config', apigw.HttpMethod.PUT],
  ['/programs/{id}/apps', apigw.HttpMethod.GET],
  ['/programs/{id}/apps/{appId}', apigw.HttpMethod.PUT],
  ['/programs/{id}/apps/{appId}', apigw.HttpMethod.DELETE],
  ['/apps/{id}/connectors/{datasetId}', apigw.HttpMethod.PUT],
  ['/apps/{id}/connectors/{datasetId}', apigw.HttpMethod.DELETE],
  ['/apps/{id}/connectors/{datasetId}/runs', apigw.HttpMethod.POST],
  ['/connector-runs/{id}', apigw.HttpMethod.GET],
  ['/tokens', apigw.HttpMethod.GET],
  ['/tokens', apigw.HttpMethod.POST],
  ['/tokens/{id}', apigw.HttpMethod.DELETE],
  ['/datasets', apigw.HttpMethod.GET],
  ['/datasets', apigw.HttpMethod.POST],
  ['/datasets/{id}', apigw.HttpMethod.GET],
  ['/datasets/{id}/profile', apigw.HttpMethod.GET],
  ['/datasets/{id}/timeline', apigw.HttpMethod.GET],
  ['/datasets/{id}/insights', apigw.HttpMethod.GET],
  ['/datasets/{id}/insights/run', apigw.HttpMethod.POST],
  ['/datasets/{id}/imports', apigw.HttpMethod.POST],
  ['/datasets/{id}/imports/{version}', apigw.HttpMethod.GET],
  ['/datasets/{id}/imports/{version}/start', apigw.HttpMethod.POST],
  ['/datasets/{id}/upload', apigw.HttpMethod.GET],
  ['/datasets/{id}/upload', apigw.HttpMethod.DELETE],
  ['/datasets/{id}/upload/parts', apigw.HttpMethod.POST],
  ['/datasets/{id}/upload/complete', apigw.HttpMethod.POST],
  ['/sources', apigw.HttpMethod.POST],
  ['/sources/{id}', apigw.HttpMethod.GET],
  ['/sources/{id}/check', apigw.HttpMethod.POST],
  ['/datasets/{id}/questions', apigw.HttpMethod.GET],
  ['/datasets/{id}/questions/{n}/drill', apigw.HttpMethod.POST],
  ['/datasets/{id}/links', apigw.HttpMethod.POST],
  ['/packs', apigw.HttpMethod.GET],
  ['/families/{id}/packs', apigw.HttpMethod.GET],
  ['/families/{id}/packs', apigw.HttpMethod.PUT],
  ['/families/remine', apigw.HttpMethod.POST],
  ['/families/{id}/nouns', apigw.HttpMethod.PUT],
  ['/families/{id}/readings', apigw.HttpMethod.PUT],
  ['/families/{id}/pipeline', apigw.HttpMethod.GET],
  ['/families/{id}/flows', apigw.HttpMethod.GET],
  ['/families/{id}/understood', apigw.HttpMethod.GET],
  ['/families/{id}/asks', apigw.HttpMethod.POST],
  ['/families/{id}/asks/{askId}', apigw.HttpMethod.GET],
  ['/families/{id}/actions/{planId}/accept', apigw.HttpMethod.POST],
  ['/families/{id}/findings', apigw.HttpMethod.GET],
  ['/families/{id}/hypotheses', apigw.HttpMethod.GET],
  ['/families/{id}/models/{finder}', apigw.HttpMethod.GET],
  ['/families/{id}/nav', apigw.HttpMethod.GET],
  ['/families/{id}/page-timings', apigw.HttpMethod.POST],
  ['/families/{id}/models/{finder}/runs', apigw.HttpMethod.POST],
  ['/families/{id}/policies/peak-fee', apigw.HttpMethod.GET],
  ['/families/{id}/policies/peak-fee', apigw.HttpMethod.PUT],
  ['/families/{id}/peak-replay', apigw.HttpMethod.GET],
  ['/families/{id}/peak-replay', apigw.HttpMethod.POST],
  ['/families/{id}/recipes', apigw.HttpMethod.GET],
  ['/families/{id}/recipes', apigw.HttpMethod.POST],
  ['/families/{id}/recipes/{rid}', apigw.HttpMethod.GET],
  ['/families/{id}/recipes/{rid}/models/{version}', apigw.HttpMethod.GET],
  ['/families/{id}/data-lineage', apigw.HttpMethod.GET],
  ['/settings/compute', apigw.HttpMethod.GET],
  ['/families/{id}/recipes/{rid}/blocks/{block}', apigw.HttpMethod.POST],
  ['/families/{id}/recipes/{rid}/experiments', apigw.HttpMethod.POST],
  ['/families/{id}/recipes/{rid}/runs', apigw.HttpMethod.POST],
  ['/families/{id}/recipes/{rid}/accept', apigw.HttpMethod.POST],
  ['/families/{id}/recipes/{rid}/rollback', apigw.HttpMethod.POST],
  ['/families/{id}/recipes/{rid}/hide', apigw.HttpMethod.POST],
  ['/families/{id}/recipes/{rid}/runs/{runId}/approve', apigw.HttpMethod.POST],
  ['/families/{id}/recipes/{rid}/runs/{runId}/blocks/{block}', apigw.HttpMethod.GET],
  ['/families/{id}/recipes/{rid}/events', apigw.HttpMethod.POST],
  ['/families/{id}/recipes/{rid}/lists', apigw.HttpMethod.GET],
  ['/families/{id}/recipes/{rid}/lists/{date}', apigw.HttpMethod.GET],
  ['/families/{id}/apps', apigw.HttpMethod.POST],
  ['/families/{id}/written-brief', apigw.HttpMethod.GET],
  ['/families/{id}/domain', apigw.HttpMethod.PUT],
  ['/pins/{id}', apigw.HttpMethod.GET],
  ['/pins/{id}/rerun', apigw.HttpMethod.POST],
  ['/lineage', apigw.HttpMethod.GET],
  ['/search', apigw.HttpMethod.GET],
  ['/about/capabilities', apigw.HttpMethod.GET],
  ['/models', apigw.HttpMethod.GET],
  ['/badges', apigw.HttpMethod.GET],
  ['/page-timings', apigw.HttpMethod.POST],
  ['/models/finders', apigw.HttpMethod.GET],
  ['/models/{name}/health', apigw.HttpMethod.GET],
  ['/models/{name}/view', apigw.HttpMethod.GET],
  ['/models/{name}/drift', apigw.HttpMethod.GET],
  ['/models/{name}/gaps', apigw.HttpMethod.GET],
  ['/models/{name}/remedy', apigw.HttpMethod.GET],
  ['/models/{name}/remedy', apigw.HttpMethod.PUT],
  ['/models/{name}/remedy/{rung}/run', apigw.HttpMethod.POST],
  ['/models/{name}/rollback', apigw.HttpMethod.POST],
  ['/memos', apigw.HttpMethod.GET],
  ['/memos', apigw.HttpMethod.POST],
  ['/memos/{id}', apigw.HttpMethod.GET],
  ['/memos/{id}', apigw.HttpMethod.PUT],
  ['/reports', apigw.HttpMethod.GET],
  ['/reports', apigw.HttpMethod.POST],
  ['/reports/{id}', apigw.HttpMethod.GET],
  ['/reports/{id}', apigw.HttpMethod.PUT],
  ['/reports/{id}', apigw.HttpMethod.DELETE],
  ['/audit', apigw.HttpMethod.GET],
  ['/datasets/{id}/home', apigw.HttpMethod.GET],
  ['/datasets/{id}/story', apigw.HttpMethod.GET],
  ['/datasets/{id}/cube', apigw.HttpMethod.POST],
  ['/datasets/{id}/asked', apigw.HttpMethod.GET],
  ['/datasets/{id}/role', apigw.HttpMethod.PUT],
  ['/datasets/{id}/enrichments/{source}', apigw.HttpMethod.POST],
  ['/datasets/{id}/guidance', apigw.HttpMethod.POST],
  ['/datasets/{id}/products', apigw.HttpMethod.GET],
  ['/datasets/{id}/customers', apigw.HttpMethod.GET],
  ['/datasets/{id}/actions', apigw.HttpMethod.GET],
  ['/datasets/{id}/actions/{actionId}/start', apigw.HttpMethod.POST],
  ['/datasets/{id}/status', apigw.HttpMethod.GET],
  ['/datasets/{id}/status', apigw.HttpMethod.PUT],
  ['/datasets/{id}/brain', apigw.HttpMethod.GET],
  ['/datasets/{id}/brain/learn', apigw.HttpMethod.POST],
  ['/datasets/{id}/brain/slots', apigw.HttpMethod.POST],
  ['/datasets/{id}/brief', apigw.HttpMethod.GET],
  ['/datasets/{id}/brief', apigw.HttpMethod.PUT],
  ['/datasets/{id}/claims', apigw.HttpMethod.GET],
  ['/datasets/{id}/proposals', apigw.HttpMethod.GET],
  ['/datasets/{id}/proposals/{goal}/decision', apigw.HttpMethod.POST],
  ['/datasets/{id}/needs', apigw.HttpMethod.GET],
  ['/datasets/{id}/needs/{needId}', apigw.HttpMethod.PUT],
  ['/datasets/{id}/needs/{needId}/request', apigw.HttpMethod.POST],
  ['/datasets/{id}/owner', apigw.HttpMethod.PUT],
  ['/datasets/{id}/checks', apigw.HttpMethod.GET],
  ['/datasets/{id}/checks/{checkId}', apigw.HttpMethod.PUT],
  ['/datasets/{id}/findings/{checkId}/expected', apigw.HttpMethod.POST],
  ['/datasets/{id}/schema', apigw.HttpMethod.PATCH],
  ['/programs', apigw.HttpMethod.GET],
  ['/programs', apigw.HttpMethod.POST],
  ['/programs/draft', apigw.HttpMethod.POST],
  ['/programs/{id}', apigw.HttpMethod.GET],
  ['/programs/{id}/preview', apigw.HttpMethod.POST],
  ['/programs/{id}/actions', apigw.HttpMethod.GET],
  ['/programs/{id}/actions', apigw.HttpMethod.PUT],
  ['/programs/{id}/runs', apigw.HttpMethod.GET],
  ['/programs/{id}/runs', apigw.HttpMethod.POST],
  ['/programs/{id}/readout', apigw.HttpMethod.GET],
  ['/programs/{id}/candidates', apigw.HttpMethod.GET],
  ['/programs/{id}/candidate', apigw.HttpMethod.GET],
  ['/runs/{id}', apigw.HttpMethod.GET],
  ['/runs/{id}/approve', apigw.HttpMethod.POST],
  ['/runs/{runId}/actions/{actionId}', apigw.HttpMethod.GET],
  ['/models/{name}', apigw.HttpMethod.GET],
  ['/models/{name}/train', apigw.HttpMethod.POST],
  ...ORG_ROUTES,
];

export const MCP_THROTTLE = { ThrottlingRateLimit: 10, ThrottlingBurstLimit: 20 };

export interface ControlStackProps extends StackProps {
  config: StageConfig;
  key: kms.IKey;
  userPool: cognito.IUserPool;
  userPoolClient: cognito.IUserPoolClient;
  apiCode: lambda.Code;
  mcpCode: lambda.Code;
  proposerCode: lambda.Code;
  arbiterCode: lambda.Code;
  executorCode: lambda.Code;
  scorerCode: lambda.Code;
  workerCode: lambda.Code;
  copierCode: lambda.Code;
  gateCode: lambda.Code;
  heavyQueryCode: lambda.Code;
  catchUpCode: lambda.Code;
  uploadProofCode: lambda.Code;
  devLoginCode: lambda.Code;
  costCheckCode: lambda.Code;
  installerCode: lambda.Code;
  appsAsset: string;
  apps: LambdaApp[];
  version: string;
  landing: s3.IBucket;
  artifacts: s3.IBucket;
  ingestJobName: string;
  profileJobName: string;
  gapsJobName: string;
  actionsStreamName: string;
  actionsStreamArn: string;
  resultsStreamName: string;
  resultsStreamArn: string;
  workgroup: string;
  tableCatalog: string;
  tableBucketArn: string;
  web?: WebAccess;
}

export interface WebAccess {
  url: string;
  bucket: s3.IBucket;
  clientId: string;
  hostedUiDomain: string;
}

export class ControlStack extends Stack {
  readonly table: dynamodb.ITableV2;
  readonly bus: events.IEventBus;
  readonly api: apigw.HttpApi;
  readonly mcp: lambda.Function;
  readonly understanding: Understanding;
  private httpStage?: apigw.HttpStage;
  private readonly config: StageConfig;
  private readonly tableBucketName: string;
  readonly ingest: IngestWorkflow;
  readonly proposer: lambda.Function;
  readonly arbiter: lambda.Function;
  readonly executor: lambda.Function;
  readonly run: RunWorkflow;
  readonly ask: AskResources;
  readonly scorer: Scorer;
  readonly apps: AppTemplates;
  readonly programSchedules: ProgramSchedules;
  readonly work: WorkQueue;
  readonly slo: SloAlarms;
  readonly install: InstallSaga;
  readonly agent: OpsAgent;

  constructor(scope: Construct, id: string, props: ControlStackProps) {
    super(scope, id, props);
    const config = (this.config = props.config);
    this.tableBucketName = props.tableCatalog.split('/')[1];
    this.table = this.createTable(config, props.key);
    this.bus = new events.EventBus(this, 'Bus', { eventBusName: busName(config) });
    const removalPolicy = pickRemovalPolicy(config);
    this.ask = new AskResources(this, 'Ask', { config, key: props.key, removalPolicy });
    this.arbiter = this.createArbiterFunction(props);
    this.executor = this.createExecutorFunction(props);
    this.apps = new AppTemplates(this, 'Apps', { ...props });
    this.programSchedules = new ProgramSchedules(this, 'ProgramSchedules', config);
    this.work = new WorkQueue(this, 'Work', { config, key: props.key, table: this.table, landing: props.landing, code: props.workerCode, removalPolicy });
    [buildQueueSendStatement(this.work.queue), new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:GenerateDataKey'], resources: [props.key.keyArn] })].forEach((st) => this.apps.connectorScheduler.addToPolicy(st));
    [this.executor, this.arbiter].forEach((fn) => buildAppExecutorStatements(config).forEach((st) => fn.addToRolePolicy(st)));
    this.grantWorkerQueries(props);
    const runProps = { ...props, table: this.table, bus: this.bus, arbiter: this.arbiter, executor: this.executor, apiFunctionArn: apiFunctionArn(config), removalPolicy, gate: this.createGates(props, removalPolicy) };
    this.run = new RunWorkflow(this, 'Run', runProps);
    this.understanding = new Understanding(this, 'Understanding', { config, removalPolicy });
    const handler = this.createApiFunction(props);
    this.grantFreeAsk(props.config, handler, true);
    buildAppApiStatements(config, this.apps.deployer.roleArn, props.artifacts, this.apps.connectorScheduler.roleArn).forEach((st) => handler.addToRolePolicy(st));
    [buildQueueSendStatement(this.work.queue), ...buildBriefReadStatements(props)].forEach((st) => handler.addToRolePolicy(st));
    this.wireApiEvents(props, handler);
    this.install = this.createInstallSaga(props, handler, removalPolicy);
    this.api = this.createHttpApi(props, handler);
    this.mcp = this.createMcpFunction(props);
    this.grantFreeAsk(props.config, this.mcp, false);
    [this.agent, this.scorer] = [this.createAgent(props, removalPolicy), this.createScorer(props)];
    this.executor.addEnvironment('CEAP_API_URL', this.api.apiEndpoint);
    addGlueEndTarget(new FixResources(this, 'Fix', { config, executor: this.executor }).rule, handler);
    if (props.web) publishWebConfig(this, props.web, this.api.apiEndpoint, config, this.run.stateMachine.stateMachineArn);
    this.proposer = this.createProposerFunction(props);
    this.ingest = new IngestWorkflow(this, 'Ingest', { ...props, table: this.table, bus: this.bus, proposer: this.proposer, apiFunctionArn: apiFunctionArn(props.config), removalPolicy, gate: runProps.gate });
    this.createUnderstandModels(props, handler, runProps.gate, removalPolicy);
    new MonitorGate(this, 'MonitorGate', { config, key: props.key, bus: this.bus, handler, removalPolicy });
    this.createDashboard(config, handler);
    this.slo = new SloAlarms(this, 'Slo', { config, key: props.key, api: this.api, queues: [this.work.queue], deadLetters: [this.work.deadLetters] });
    this.addOutputs();
  }

  private addOutputs(): void {
    new CfnOutput(this, 'ApiUrl', { key: 'ApiUrl', value: this.api.apiEndpoint });
    new CfnOutput(this, 'StateTableName', { key: 'StateTableName', value: this.table.tableName });
    new CfnOutput(this, 'BusName', { key: 'BusName', value: this.bus.eventBusName });
    new CfnOutput(this, 'KnowledgeBaseId', { key: 'KnowledgeBaseId', value: this.understanding.knowledgeBaseId });
  }

  private grantWorkerQueries(props: ControlStackProps): void {
    const worker = this.work.worker;
    grantLogRuns(worker, props.config, this.table);
    worker.addEnvironment('CEAP_ATHENA_WORKGROUP', props.workgroup);
    worker.addEnvironment('CEAP_TABLE_CATALOG', props.tableCatalog);
    buildQueryStatements({ ...props, table: this.table }).forEach((st) => worker.addToRolePolicy(st));
    grantTables(this, 'WorkerLake', {
      config: this.config, tableBucketName: this.tableBucketName, database: NAMESPACE, roleArn: worker.role!.roleArn, permissions: READER_TABLE_PERMISSIONS,
    });
  }

  private createTable(config: StageConfig, key: kms.IKey): dynamodb.TableV2 {
    return new dynamodb.TableV2(this, 'State', {
      tableName: stateTableName(config),
      partitionKey: { name: 'pk', type: dynamodb.AttributeType.STRING },
      sortKey: { name: 'sk', type: dynamodb.AttributeType.STRING },
      globalSecondaryIndexes: [
        {
          indexName: RUN_INDEX,
          partitionKey: { name: 'gsi1pk', type: dynamodb.AttributeType.STRING },
          sortKey: { name: 'gsi1sk', type: dynamodb.AttributeType.STRING },
        },
        {
          indexName: UNIT_INDEX,
          partitionKey: { name: 'gsi2pk', type: dynamodb.AttributeType.STRING },
          sortKey: { name: 'gsi2sk', type: dynamodb.AttributeType.STRING },
        },
      ],
      billing: dynamodb.Billing.onDemand(),
      dynamoStream: dynamodb.StreamViewType.NEW_IMAGE,
      pointInTimeRecoverySpecification: { pointInTimeRecoveryEnabled: true },
      encryption: dynamodb.TableEncryptionV2.customerManagedKey(key),
      removalPolicy: pickRemovalPolicy(config),
    });
  }

  private createInstallSaga(props: ControlStackProps, handler: lambda.Function, removalPolicy: RemovalPolicy): InstallSaga {
    const saga = new InstallSaga(this, 'Install', {
      config: props.config, key: props.key, table: this.table, artifacts: props.artifacts, code: props.installerCode,
      deployerRoleArn: this.apps.deployer.roleArn, codePrefix: this.apps.prefix, removalPolicy,
    });
    saga.stateMachine.grantStartExecution(handler);
    handler.addEnvironment('CEAP_INSTALL_MACHINE', saga.stateMachine.stateMachineArn);
    return saga;
  }

  private createDashboard(config: StageConfig, handler: lambda.Function): void {
    new OpsDashboard(this, 'Ops', {
      config, api: this.api, queue: this.work.queue, deadLetters: this.work.deadLetters,
      functions: { api: handler, installer: this.install.fn, mcp: this.mcp, proposer: this.proposer, arbiter: this.arbiter, executor: this.executor, scorer: this.scorer.fn, worker: this.work.worker },
      appCallLogs: [`/aws/lambda/${this.executor.functionName}`],
    });
  }

  private createLogGroup(id: string, name: string, config: StageConfig): logs.LogGroup {
    return new logs.LogGroup(this, id, {
      logGroupName: name,
      retention: logs.RetentionDays.ONE_MONTH,
      removalPolicy: pickRemovalPolicy(config),
    });
  }

  // createUnderstandModels runs the finders after each cube. The analyst, checker and proposer are the API code in a
  // function of their own, with the API role and a timeout long enough for one model call or one idea's queries.
  private createUnderstandModels(props: ControlStackProps, api: lambda.Function, gate: lambda.IFunction, removalPolicy: RemovalPolicy): void {
    const { config } = props;
    const name = `ceap-${config.stage}-analyst`;
    const logGroup = this.createLogGroup('AnalystLogs', `/aws/lambda/${name}`, config);
    logGroup.grantWrite(api.role!);
    const analyst = new lambda.Function(this, 'Analyst', {
      functionName: name, runtime: lambda.Runtime.PROVIDED_AL2023, architecture: lambda.Architecture.ARM_64, tracing: lambda.Tracing.ACTIVE,
      handler: 'bootstrap', code: props.apiCode, memorySize: API_MEMORY_MB, timeout: Duration.minutes(ANALYST_TIMEOUT_MINUTES), role: api.role,
      logGroup, environment: this.buildApiEnvironment(props),
    });
    new UnderstandModels(this, 'UnderstandModels', {
      config, key: props.key, table: this.table, artifacts: props.artifacts, bus: this.bus, gate, catchUpCode: props.catchUpCode,
      apiFunctionArn: api.functionArn, heavyQueryArn: `arn:aws:lambda:${config.region}:${config.account}:function:${heavyQueryName(config)}`,
      analystArn: analyst.functionArn, checkerArn: analyst.functionArn, actionsArn: analyst.functionArn, removalPolicy,
    });
    new CostCheck(this, 'CostCheck', { config, table: this.table, key: props.key, code: props.costCheckCode, removalPolicy });
  }

  /** wireRegistrySync lets the API call the registry sync and the endpoints Lambda after a move. */
  private static wireRegistrySync(config: StageConfig, handler: lambda.Function): void {
    handler.addToRolePolicy(new iam.PolicyStatement({ sid: 'InvokeRegistrySync', actions: ['lambda:InvokeFunction'], resources: [registrySyncArn(config)] }));
    handler.addEnvironment('CEAP_REGISTRY_SYNC_FUNCTION', registrySyncName(config));
    handler.addToRolePolicy(new iam.PolicyStatement({ sid: 'InvokeEndpoints', actions: ['lambda:InvokeFunction'], resources: [endpointsArn(config)] }));
    handler.addEnvironment('CEAP_ENDPOINTS_FUNCTION', endpointsName(config));
  }

  private createApiFunction(props: ControlStackProps): lambda.Function {
    const { config } = props;
    const name = `ceap-${config.stage}-api`;
    const logGroup = this.createLogGroup('ApiLogs', `/aws/lambda/${name}`, config);
    addShadowRefusalFilter(this, 'ApiShadowRefusals', logGroup, config);
    const role = this.createApiRole(props, name, logGroup);
    new iam.ManagedPolicy(this, 'ApiImportsPolicy', { managedPolicyName: `${name}-imports`, roles: [role], statements: buildImportApiStatements(config) });
    return new lambda.Function(this, 'Api', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      tracing: lambda.Tracing.ACTIVE,
      handler: 'bootstrap',
      code: props.apiCode,
      memorySize: API_MEMORY_MB,
      timeout: Duration.seconds(API_TIMEOUT_SECONDS),
      role,
      logGroup,
      environment: this.buildApiEnvironment(props),
    });
  }

  // grantFreeAsk lets a function answer free asks: search the knowledge base, call the ask model and start the heavy
  // query runner. Only the API writes entries.
  private grantFreeAsk(config: StageConfig, fn: lambda.Function, writes: boolean): void {
    const statements = [...this.understanding.readStatements(), ...buildAskModelStatements(config),
      new iam.PolicyStatement({ actions: ['lambda:InvokeFunction'], resources: [`arn:aws:lambda:${config.region}:${config.account}:function:${heavyQueryName(config)}`] })];
    if (writes) statements.push(...this.understanding.writeStatements());
    statements.forEach((st) => fn.addToRolePolicy(st));
  }

  private wireApiEvents(props: ControlStackProps, handler: lambda.Function): void {
    ControlStack.wireRegistrySync(props.config, handler);
    new AuditArchive(this, 'Audit', { config: props.config, key: props.key, table: this.table, handler });
    const pushTest = new PushTestTopic(this, 'PushTest', { config: props.config, key: props.key, removalPolicy: pickRemovalPolicy(props.config) });
    handler.addToRolePolicy(pushTest.publishStatement());
    handler.addEnvironment('CEAP_PUSH_TEST_TOPIC', pushTest.topic.topicArn);
    this.programSchedules.buildApiStatements(props.config).forEach((st) => handler.addToRolePolicy(st));
    handler.addToRolePolicy(new iam.PolicyStatement({ actions: ['lambda:InvokeFunction'], resources: [apiFunctionArn(props.config)] }));
    addReceiptsRule(this, props.config, props.artifacts, handler);
    buildBlockAppApiStatements(props.artifacts).forEach((st) => handler.addToRolePolicy(st));
    buildEndpointCallStatements(props.config).forEach((st) => handler.addToRolePolicy(st));
    addBrainSchedule(this, props.config, handler);
    addUnderstandSchedule(this, props.config, handler);
    addModelListRule(this, props.config, handler);
    addOrgDailySchedule(this, props.config, handler);
    [buildAlarmReadStatement(), buildShadowReadStatement()].forEach((st) => handler.addToRolePolicy(st));
  }

  private buildApiEnvironment(props: ControlStackProps): Record<string, string> {
    const { config } = props;
    return {
      CEAP_STAGE: config.stage,
      CEAP_TABLE_NAME: this.table.tableName, CEAP_BUS_NAME: this.bus.eventBusName,
      CEAP_VERSION: props.version,
      CEAP_LANDING_BUCKET: props.landing.bucketName, CEAP_TABLE_BUCKET_ARN: props.tableBucketArn, CEAP_PERSONAL_TABLE_BUCKET_ARN: personalTableBucketArn(config),
      CEAP_ATHENA_WORKGROUP: props.workgroup,
      CEAP_TABLE_CATALOG: props.tableCatalog,
      CEAP_BEDROCK_MODEL_ID: config.bedrockModelId,
      CEAP_ASK_MODEL_ID: ASK_PROFILE, CEAP_ASK_WORDS_MODEL_ID: WORDS_PROFILE, CEAP_KB_ID: this.understanding.knowledgeBaseId, CEAP_KB_DATA_SOURCE: this.understanding.dataSourceId,
      CEAP_HEAVY_QUERY_FUNCTION: heavyQueryName(config),
      CEAP_RUN_STATE_MACHINE: this.run.stateMachine.stateMachineArn,
      CEAP_USER_POOL_ID: props.userPool.userPoolId,
      CEAP_KEY_ID: props.key.keyArn,
      CEAP_ANSWER_KEY_SECRET: answerKeyName(config),
      CEAP_RESULTS_STREAM: props.resultsStreamName,
      CEAP_ARTIFACTS_BUCKET: props.artifacts.bucketName,
      CEAP_TRAIN_STATE_MACHINE: buildTrainArn(config),
      CEAP_APP_DEPLOYER_ROLE: this.apps.deployer.roleArn,
      CEAP_APP_CODE_PREFIX: this.apps.prefix,
      CEAP_CONNECTOR_TARGET_ARN: this.work.queue.queueArn,
      CEAP_WORK_QUEUE_URL: this.work.queue.queueUrl,
      CEAP_CONNECTOR_ROLE_ARN: this.apps.connectorScheduler.roleArn,
      CEAP_PROGRAM_SCHEDULE_ROLE_ARN: this.programSchedules.role.roleArn,
      CEAP_API_FUNCTION_ARN: apiFunctionArn(config),
      CEAP_CHECKS_JOB: checksJobName(config), CEAP_CHECKS_STATE_MACHINE: checksMachineArn(config),
      CEAP_IMPORT_STATE_MACHINE: importMachineArn(config), CEAP_LOGRUN_STATE_MACHINE: logrunMachineArn(config),
      CEAP_COPIER_FUNCTION: copierName(config), CEAP_COPIER_ROLE_ARN: copierRoleArn(config),
      CEAP_DATA_JOBS_USD: String(config.limits.dataJobsUsd), CEAP_UPLOAD_MAX_BYTES: String(config.upload.maxBytes), ...computeEnv(config),
      CEAP_OPEN_BUCKETS: JSON.stringify(config.openBuckets),
      CEAP_SOURCE_ACCOUNTS: config.sourceAccounts.join(','),
      CEAP_ANOMALY_JOB: anomalyJobName(config), CEAP_ROLLUP_JOB: rollupJobName(config), CEAP_CUBE_JOB: cubeJobName(config),
      CEAP_CUBE_SIZING: JSON.stringify({ maxWorkers: config.glue.maxWorkers, rowsPerWorkerSecond: config.glue.tableRowsPerWorkerSecond, targetHours: config.glue.targetHours }),
      CEAP_STATUS_JOB: statusJobName(config),
      CEAP_BRAIN_JOB: brainJobName(config), CEAP_MONITOR_JOB: monitorJobName(config), CEAP_FORECAST_JOB: finderJobName(config, 'find-forecast'),
      CEAP_BRAINLEARN_STATE_MACHINE: brainLearnArn(config), CEAP_OUTCOMESCORE_STATE_MACHINE: outcomeScoreArn(config), CEAP_SLOTRUN_STATE_MACHINE: slotRunArn(config),
      CEAP_RECIPE_STATE_MACHINES: JSON.stringify(Object.fromEntries(RECIPE_FLOWS.map((f) => [f, recipeMachineArn(config, f)]))), CEAP_RECIPE_EVENTS_FUNCTION: recipeEventsName(config),
    };
  }

  private createScorer(props: ControlStackProps): Scorer {
    const name = `ceap-${props.config.stage}-scorer`;
    return new Scorer(this, 'Scorer', {
      ...props,
      table: this.table,
      bus: this.bus,
      executor: this.executor,
      api: this.api,
      code: props.scorerCode,
      logGroup: this.createLogGroup('ScorerLogs', `/aws/lambda/${name}`, props.config),
    });
  }

  private createMcpFunction(props: ControlStackProps): lambda.Function {
    const name = `ceap-${props.config.stage}-mcp`;
    const logGroup = this.createLogGroup('McpLogs', `/aws/lambda/${name}`, props.config);
    addShadowRefusalFilter(this, 'McpShadowRefusals', logGroup, props.config);
    const statements = buildMcpStatements({ ...props, table: this.table, bus: this.bus, runMachineArn: this.run.stateMachine.stateMachineArn });
    const fn = new lambda.Function(this, 'Mcp', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      tracing: lambda.Tracing.ACTIVE,
      handler: 'bootstrap',
      code: props.mcpCode,
      memorySize: 512,
      timeout: Duration.seconds(25),
      role: this.createRole('McpRole', name, logGroup, statements),
      logGroup,
      environment: this.buildApiEnvironment(props),
    });
    this.addMcpRoute(fn);
    return fn;
  }

  private createAgent(props: ControlStackProps, removalPolicy: RemovalPolicy): OpsAgent {
    const statements = [
      new iam.PolicyStatement({ actions: ['bedrock:InvokeModel'], resources: [buildModelArn(props.config)] }),
      ...buildQueryStatements({ ...props, table: this.table }),
    ];
    const agent = new OpsAgent(this, 'Agent', {
      config: props.config, key: props.key, table: this.table, bus: this.bus, runMachineArn: this.run.stateMachine.stateMachineArn,
      code: props.mcpCode, environment: this.buildApiEnvironment(props), statements, removalPolicy,
    });
    grantTables(this, 'AgentLake', {
      config: this.config, tableBucketName: this.tableBucketName, database: NAMESPACE, roleArn: agent.fn.role!.roleArn, permissions: READER_TABLE_PERMISSIONS,
    });
    return agent;
  }

  private addMcpRoute(handler: lambda.IFunction): void {
    const integration = new HttpLambdaIntegration('Mcp', handler);
    const [route] = this.api.addRoutes({ path: '/mcp', methods: [apigw.HttpMethod.ANY], integration });
    const stage = this.httpStage?.node.defaultChild as apigw.CfnStage;
    stage.routeSettings = { ...(stage.routeSettings as Record<string, unknown>), 'ANY /mcp': MCP_THROTTLE };
    stage.node.addDependency(route);
  }

  private createRole(id: string, name: string, logGroup: logs.ILogGroup, statements: iam.PolicyStatement[]): iam.Role {
    const role = new iam.Role(this, id, {
      roleName: `${name}-${this.region}`,
      assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com'),
    });
    role.addToPolicy(
      new iam.PolicyStatement({
        actions: ['logs:CreateLogStream', 'logs:PutLogEvents'],
        resources: [logGroup.logGroupArn],
      }),
    );
    for (const statement of statements) {
      role.addToPolicy(statement);
    }
    grantTables(this, `${id}Lake`, {
      config: this.config,
      tableBucketName: this.tableBucketName,
      database: NAMESPACE,
      roleArn: role.roleArn,
      permissions: READER_TABLE_PERMISSIONS,
    });
    Validations.of(role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'Wildcards are limited to the uploads/ and athena/ prefixes, the stage table catalog and the stage table bucket tables.',
    });
    return role;
  }

  private createApiRole(props: ControlStackProps, name: string, logGroup: logs.ILogGroup): iam.Role {
    const statements = buildApiStatements({
      ...props,
      table: this.table,
      bus: this.bus,
      runMachineArn: this.run.stateMachine.stateMachineArn,
      userPoolArn: props.userPool.userPoolArn,
      answerKeyArn: this.ask.answerKey.secretArn,
    });
    return this.createRole('ApiRole', name, logGroup, statements);
  }

  private createProposerFunction(props: ControlStackProps): lambda.Function {
    const { config } = props;
    const name = `ceap-${config.stage}-proposer`;
    const logGroup = this.createLogGroup('ProposerLogs', `/aws/lambda/${name}`, config);
    const statements = buildProposerStatements({ ...props, table: this.table });
    return new lambda.Function(this, 'Proposer', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      tracing: lambda.Tracing.ACTIVE,
      handler: 'bootstrap',
      code: props.proposerCode,
      memorySize: 256,
      timeout: Duration.seconds(120),
      role: this.createRole('ProposerRole', name, logGroup, statements),
      logGroup,
      environment: {
        CEAP_STAGE: config.stage,
        CEAP_TABLE_NAME: this.table.tableName,
        CEAP_ATHENA_WORKGROUP: props.workgroup,
        CEAP_TABLE_CATALOG: props.tableCatalog,
        CEAP_BEDROCK_MODEL_ID: config.proposerModelId,
      },
    });
  }

  // createGates makes the budget gate the state machines call and the heavy query runner, the heavy workgroup's only caller.
  private createGates(props: ControlStackProps, removalPolicy: RemovalPolicy): lambda.Function {
    const base = { ...props, table: this.table, removalPolicy };
    new HeavyQuery(this, 'HeavyQuery', { ...base, code: props.heavyQueryCode });
    if (props.config.stage !== 'prod') new UploadProof(this, 'UploadProof', { config: props.config, code: props.uploadProofCode, removalPolicy });
    return new GateFunction(this, 'Gate', { ...base, code: props.gateCode }).fn;
  }

  private createArbiterFunction(props: ControlStackProps): lambda.Function {
    const { config } = props;
    const name = `ceap-${config.stage}-arbiter`;
    const logGroup = this.createLogGroup('ArbiterLogs', `/aws/lambda/${name}`, config);
    const statements = buildArbiterStatements({ ...props, table: this.table, bus: this.bus, answerKeyArn: this.ask.answerKey.secretArn });
    return new lambda.Function(this, 'Arbiter', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      tracing: lambda.Tracing.ACTIVE,
      handler: 'bootstrap',
      code: props.arbiterCode,
      memorySize: 1024,
      timeout: Duration.seconds(Math.min(CHOOSE_TIMEOUT_SECONDS, ARBITRATE_TIMEOUT_SECONDS) - 60),
      role: this.createRole('ArbiterRole', name, logGroup, statements),
      logGroup,
      environment: {
        CEAP_STAGE: config.stage,
        CEAP_TABLE_NAME: this.table.tableName,
        CEAP_BUS_NAME: this.bus.eventBusName,
        CEAP_ATHENA_WORKGROUP: props.workgroup,
        CEAP_TABLE_CATALOG: props.tableCatalog,
        CEAP_ACTIONS_STREAM: props.actionsStreamName,
        CEAP_ARTIFACTS_BUCKET: props.artifacts.bucketName,
        CEAP_ANSWER_KEY_SECRET: answerKeyName(config),
        CEAP_BATCH_SIZE: String(config.run.batchSize),
      },
    });
  }

  private createExecutorFunction(props: ControlStackProps): lambda.Function {
    const { config } = props;
    const name = `ceap-${config.stage}-executor`;
    const logGroup = this.createLogGroup('ExecutorLogs', `/aws/lambda/${name}`, config);
    const access = { ...props, table: this.table, bus: this.bus, answerKeyArn: this.ask.answerKey.secretArn, configSetName: this.ask.configSet.configurationSetName };
    const statements = buildExecutorStatements(access).concat(buildAssumePersonalReadStatement(config));
    const role = this.createRole('ExecutorRole', name, logGroup, statements);
    const probe = `arn:aws:iam::${config.account}:role/${probeRoleName(config)}`;
    new PersonalReadRole(this, 'PersonalRead', { config, dataKey: props.key, artifactsBucketArn: props.artifacts.bucketArn, trusted: [role.roleArn, probe] });
    return new lambda.Function(this, 'Executor', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      tracing: lambda.Tracing.ACTIVE,
      handler: 'bootstrap',
      code: props.executorCode,
      memorySize: 512,
      timeout: Duration.seconds(EXECUTE_TIMEOUT_SECONDS - 5),
      role,
      logGroup,
      environment: {
        CEAP_STAGE: config.stage,
        CEAP_TABLE_NAME: this.table.tableName,
        CEAP_BUS_NAME: this.bus.eventBusName,
        CEAP_ARTIFACTS_BUCKET: props.artifacts.bucketName,
        CEAP_ACTIONS_STREAM: props.actionsStreamName,
        CEAP_RESULTS_STREAM: props.resultsStreamName,
        CEAP_ANSWER_KEY_SECRET: answerKeyName(config),
        CEAP_ASKS_CONFIG_SET: this.ask.configSet.configurationSetName,
        CEAP_ATHENA_WORKGROUP: props.workgroup,
        CEAP_TABLE_CATALOG: props.tableCatalog,
        CEAP_PERSONAL_CATALOG: personalCatalog(config),
        CEAP_PERSONAL_READ_ROLE: personalReadRoleArn(config),
        CEAP_PERSONAL_WORKGROUP: personalWorkgroupName(config),
        CEAP_KEY_ID: props.key.keyArn,
      },
    });
  }

  private createHttpApi(props: ControlStackProps, handler: lambda.IFunction): apigw.HttpApi {
    const { config } = props;
    const issuer = `https://cognito-idp.${config.region}.amazonaws.com/${props.userPool.userPoolId}`;
    const api = new apigw.HttpApi(this, 'HttpApi', {
      apiName: `ceap-${config.stage}-api`,
      createDefaultStage: false,
      defaultAuthorizer: new HttpJwtAuthorizer('CognitoJwt', issuer, {
        authorizerName: `ceap-${config.stage}-jwt`,
        jwtAudience: [props.userPoolClient.userPoolClientId, ...(props.web ? [props.web.clientId] : [])],
      }),
      corsPreflight: props.web ? buildCors(props.web.url) : undefined,
    });
    const accessLogs = this.createLogGroup('AccessLogs', `/aws/apigateway/ceap-${config.stage}-api`, config);
    this.httpStage = new apigw.HttpStage(this, 'DefaultStage', {
      httpApi: api,
      stageName: '$default',
      autoDeploy: true,
      throttle: { rateLimit: 50, burstLimit: 100 },
      accessLogSettings: {
        destination: new apigw.LogGroupLogDestination(accessLogs),
        format: AccessLogFormat.jsonWithStandardFields(),
      },
    });
    const integration = new HttpLambdaIntegration('Api', handler, { scopePermissionToRoute: false });
    for (const [path, method] of ROUTES) {
      api.addRoutes({ path, methods: [method], integration });
    }
    for (const [path, method] of listPublicRoutes(config)) {
      for (const route of api.addRoutes({ path, methods: [method], integration, authorizer: new apigw.HttpNoneAuthorizer() })) {
        Validations.of(route).acknowledge({ id: 'AwsSolutions-APIG4', reason: 'An answer carries a signed, expiring token and the non-prod test webhook an HMAC signature; each is the credential.' });
      }
    }
    if (hasDevLogin(config) && props.web) {
      new DevLogin(this, 'DevLogin', { config, code: props.devLoginCode, api, stage: this.httpStage, userPool: props.userPool, webClientId: props.web.clientId, cliClientId: props.userPoolClient.userPoolClientId, removalPolicy: pickRemovalPolicy(config) });
    }
    return api;
  }
}

export function personalTableBucketArn(config: StageConfig): string {
  return `arn:aws:s3tables:${config.region}:${config.account}:bucket/${personalBucketName(config)}`;
}

export function buildBriefReadStatements(props: Pick<ControlStackProps, 'config' | 'tableBucketArn' | 'landing'>): iam.PolicyStatement[] {
  return [
    new iam.PolicyStatement({ actions: ['s3tables:ListTables'], resources: [props.tableBucketArn, personalTableBucketArn(props.config)] }),
    new iam.PolicyStatement({ actions: ['s3:ListBucket'], resources: [props.landing.bucketArn] }),
  ];
}
