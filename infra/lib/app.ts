import * as path from 'path';
import { App, Tags } from 'aws-cdk-lib';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { listLambdaApps } from './app-stack';
import { ControlStack, WebAccess } from './control-stack';
import { DataStack } from './data-stack';
import { FoundationStack } from './foundation-stack';
import { listRankedPrograms } from './ml-programs';
import { MlStack } from './ml-stack';
import { loadStageConfig } from './stage-config';
import { WebStack } from './web-stack';

export const STAGE_TAG = 'ceap:stage';
export const DEFAULT_API_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'api');
export const DEFAULT_MCP_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'mcp');
export const DEFAULT_PROPOSER_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'proposer');
export const DEFAULT_ARBITER_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'arbiter');
export const DEFAULT_EXECUTOR_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'executor');
export const DEFAULT_WEB_DIST = path.join(__dirname, '..', '..', 'web', 'dist');
export const DEFAULT_APPS_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'apps');
export const DEFAULT_SCORER_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'scorer');
export const DEFAULT_WORKER_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'worker');
export const DEFAULT_COPIER_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'copier');
export const DEFAULT_GATE_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'gate');
export const DEFAULT_HEAVY_QUERY_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'heavy-query');
export const DEFAULT_UPLOAD_PROOF_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'upload-proof');
export const DEFAULT_DEV_LOGIN_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'dev-login');
export const DEFAULT_CATCH_UP_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'catchup');
export const DEFAULT_COST_CHECK_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'costcheck');
export const DEFAULT_BLOCKRUN_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'blockrun');
export const DEFAULT_REGISTRY_SYNC_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'registrysync');
export const DEFAULT_ENDPOINTS_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'endpoints');
export const DEFAULT_RECIPE_EVENTS_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'recipe-events');
export const DEFAULT_INSTALLER_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'installer');

function loadCode(app: App, key: string, fallback: string): lambda.Code {
  return lambda.Code.fromAsset(app.node.tryGetContext(key) ?? fallback);
}

function loadCodes(app: App) {
  return {
    apiCode: loadCode(app, 'apiAsset', DEFAULT_API_ASSET),
    mcpCode: loadCode(app, 'mcpAsset', DEFAULT_MCP_ASSET),
    proposerCode: loadCode(app, 'proposerAsset', DEFAULT_PROPOSER_ASSET),
    arbiterCode: loadCode(app, 'arbiterAsset', DEFAULT_ARBITER_ASSET),
    executorCode: loadCode(app, 'executorAsset', DEFAULT_EXECUTOR_ASSET),
    scorerCode: loadCode(app, 'scorerAsset', DEFAULT_SCORER_ASSET),
    workerCode: loadCode(app, 'workerAsset', DEFAULT_WORKER_ASSET),
    installerCode: loadCode(app, 'installerAsset', DEFAULT_INSTALLER_ASSET),
    copierCode: loadCode(app, 'copierAsset', DEFAULT_COPIER_ASSET),
    gateCode: loadCode(app, 'gateAsset', DEFAULT_GATE_ASSET),
    heavyQueryCode: loadCode(app, 'heavyQueryAsset', DEFAULT_HEAVY_QUERY_ASSET),
    catchUpCode: loadCode(app, 'catchUpAsset', DEFAULT_CATCH_UP_ASSET),
    uploadProofCode: loadCode(app, 'uploadProofAsset', DEFAULT_UPLOAD_PROOF_ASSET),
    devLoginCode: loadCode(app, 'devLoginAsset', DEFAULT_DEV_LOGIN_ASSET),
    costCheckCode: loadCode(app, 'costCheckAsset', DEFAULT_COST_CHECK_ASSET),
  };
}

function loadApps(app: App) {
  return {
    appsAsset: app.node.tryGetContext('appsAsset') ?? DEFAULT_APPS_ASSET,
    apps: listLambdaApps(),
    version: app.node.tryGetContext('version') ?? 'dev',
  };
}

export function buildMlStack(app: App, id: string, foundation: FoundationStack, data: DataStack): MlStack {
  const config = loadStageConfig(app);
  return new MlStack(app, id, {
    env: { account: config.account, region: config.region },
    config,
    key: foundation.key,
    artifacts: foundation.artifacts,
    featuresJobName: data.jobs.featuresJobName,
    trainJobName: data.jobs.trainJobName,
    scoreJobName: data.jobs.scoreJobName,
    brainJobName: data.jobs.brainJobName,
    programs: listRankedPrograms(),
    blockRunCode: loadCode(app, 'blockRunAsset', DEFAULT_BLOCKRUN_ASSET),
    recipeEventsCode: loadCode(app, 'recipeEventsAsset', DEFAULT_RECIPE_EVENTS_ASSET),
    registrySyncCode: loadCode(app, 'registrySyncAsset', DEFAULT_REGISTRY_SYNC_ASSET),
    endpointsCode: loadCode(app, 'endpointsAsset', DEFAULT_ENDPOINTS_ASSET),
  });
}

export function buildWebAccess(web: WebStack, foundation: FoundationStack): WebAccess {
  return {
    url: web.url,
    bucket: web.bucket,
    clientId: foundation.webClient?.userPoolClientId ?? '',
    hostedUiDomain: foundation.hostedUiDomain ?? '',
  };
}

export function buildEdgeStacks(app: App, prefix: string): { web: WebStack; foundation: FoundationStack } {
  const config = loadStageConfig(app);
  const env = { account: config.account, region: config.region };
  Tags.of(app).add(STAGE_TAG, config.stage);
  const distDir = app.node.tryGetContext('webDist') ?? DEFAULT_WEB_DIST;
  const web = new WebStack(app, `${prefix}-web`, { env, config, distDir });
  const foundation = new FoundationStack(app, `${prefix}-foundation`, { env, config, webUrl: web.url });
  foundation.addStackDependency(web);
  return { web, foundation };
}

export function buildApp(app: App): App {
  const config = loadStageConfig(app);
  const env = { account: config.account, region: config.region };
  const prefix = `ceap-${config.stage}`;
  const { web, foundation } = buildEdgeStacks(app, prefix);
  const data = new DataStack(app, `${prefix}-data`, {
    env,
    config,
    key: foundation.key,
    landing: foundation.landing,
    artifacts: foundation.artifacts,
  });
  const control = new ControlStack(app, `${prefix}-control`, {
    env,
    config,
    key: foundation.key,
    userPool: foundation.userPool,
    userPoolClient: foundation.userPoolClient,
    ...loadCodes(app),
    ...loadApps(app),
    landing: foundation.landing,
    artifacts: foundation.artifacts,
    ingestJobName: data.jobs.ingestJobName,
    profileJobName: data.jobs.profileJobName,
    gapsJobName: data.jobs.gapsJobName,
    actionsStreamName: data.lake.actionsStreamName,
    actionsStreamArn: data.lake.actionsStreamArn,
    resultsStreamName: data.lake.resultsStreamName,
    resultsStreamArn: data.lake.resultsStreamArn,
    workgroup: data.workgroup,
    tableCatalog: data.tableCatalog,
    tableBucketArn: data.tableBucketArn,
    web: buildWebAccess(web, foundation),
  });
  const ml = buildMlStack(app, `${prefix}-ml`, foundation, data);
  data.addStackDependency(foundation);
  control.addStackDependency(data);
  ml.addStackDependency(control);
  return app;
}
