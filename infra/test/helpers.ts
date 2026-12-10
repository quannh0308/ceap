import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { App, Validations } from 'aws-cdk-lib';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { AwsSolutionsChecks } from 'cdk-nag';
import { ControlStack } from '../lib/control-stack';
import { DataStack } from '../lib/data-stack';
import { FoundationStack } from '../lib/foundation-stack';
import { StageConfig } from '../lib/stage-config';

export const testConfig: StageConfig = {
  stage: 'test',
  account: '123456789012',
  region: 'eu-west-1',
  alarmEmail: 'ops@example.com',
  monthlyBudgetUsd: 20,
  removal: 'destroy',
  bedrockModelId: 'anthropic.claude-3-haiku-20240307-v1:0',
};

export const env = { account: testConfig.account, region: testConfig.region };

export function newCheckedApp(): App {
  const app = new App();
  Validations.of(app).addPlugins(new AwsSolutionsChecks(app));
  return app;
}

export function expectNagClean(app: App): void {
  expect(() => app.synth()).not.toThrow();
}

export function fakeApiAsset(): string {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ceap-api-'));
  fs.writeFileSync(path.join(dir, 'bootstrap'), 'fake');
  return dir;
}

export interface Stacks {
  foundation: FoundationStack;
  data: DataStack;
  control: ControlStack;
}

export function buildStacks(app: App): Stacks {
  const config = testConfig;
  const foundation = new FoundationStack(app, 'ceap-test-foundation', { env, config });
  const data = new DataStack(app, 'ceap-test-data', {
    env,
    config,
    key: foundation.key,
    landing: foundation.landing,
    artifacts: foundation.artifacts,
  });
  const control = new ControlStack(app, 'ceap-test-control', {
    env,
    config,
    key: foundation.key,
    userPool: foundation.userPool,
    userPoolClient: foundation.userPoolClient,
    apiCode: lambda.Code.fromAsset(fakeApiAsset()),
    mcpCode: lambda.Code.fromAsset(fakeApiAsset()),
    proposerCode: lambda.Code.fromAsset(fakeApiAsset()),
    arbiterCode: lambda.Code.fromAsset(fakeApiAsset()),
    executorCode: lambda.Code.fromAsset(fakeApiAsset()),
    version: 'abc1234',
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
  return { foundation, data, control };
}
