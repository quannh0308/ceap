import * as path from 'path';
import { App } from 'aws-cdk-lib';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { ControlStack } from './control-stack';
import { DataStack } from './data-stack';
import { FoundationStack } from './foundation-stack';
import { loadStageConfig } from './stage-config';

export const DEFAULT_API_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'api');
export const DEFAULT_PROPOSER_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'proposer');
export const DEFAULT_ARBITER_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'arbiter');
export const DEFAULT_EXECUTOR_ASSET = path.join(__dirname, '..', '..', 'services', 'build', 'executor');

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
    apiCode: lambda.Code.fromAsset(app.node.tryGetContext('apiAsset') ?? DEFAULT_API_ASSET),
    proposerCode: lambda.Code.fromAsset(app.node.tryGetContext('proposerAsset') ?? DEFAULT_PROPOSER_ASSET),
    arbiterCode: lambda.Code.fromAsset(app.node.tryGetContext('arbiterAsset') ?? DEFAULT_ARBITER_ASSET),
    executorCode: lambda.Code.fromAsset(app.node.tryGetContext('executorAsset') ?? DEFAULT_EXECUTOR_ASSET),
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
