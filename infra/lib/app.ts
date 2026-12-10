import * as path from 'path';
import { App } from 'aws-cdk-lib';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { ControlStack } from './control-stack';
import { DataStack } from './data-stack';
import { FoundationStack } from './foundation-stack';
import { loadStageConfig } from './stage-config';

export const DEFAULT_API_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'api');
export const DEFAULT_MCP_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'mcp');
export const DEFAULT_PROPOSER_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'proposer');
export const DEFAULT_ARBITER_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'arbiter');
export const DEFAULT_EXECUTOR_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'executor');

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
  };
}

export function buildApp(app: App): App {
  const config = loadStageConfig(app);
  const env = { account: config.account, region: config.region };
  const prefix = `ceap-${config.stage}`;
  const foundation = new FoundationStack(app, `${prefix}-foundation`, { env, config });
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
    version: app.node.tryGetContext('version') ?? 'dev',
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
  });
  data.addStackDependency(foundation);
  control.addStackDependency(data);
  return app;
}
