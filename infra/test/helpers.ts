import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { App, Validations } from 'aws-cdk-lib';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { AwsSolutionsChecks } from 'cdk-nag';
import { ControlStack } from '../lib/control-stack';
import { DataStack } from '../lib/data-stack';
import { FoundationStack } from '../lib/foundation-stack';
import { listRankedPrograms } from '../lib/ml-programs';
import { MlStack } from '../lib/ml-stack';
import { DEFAULT_GLUE, StageConfig } from '../lib/stage-config';
import { WebStack } from '../lib/web-stack';
import { buildWebAccess } from '../lib/app';

export const testConfig: StageConfig = {
  stage: 'test',
  account: '123456789012',
  region: 'eu-west-1',
  alarmEmail: 'ops@example.com',
  monthlyBudgetUsd: 20,
  removal: 'destroy',
  bedrockModelId: 'anthropic.claude-3-haiku-20240307-v1:0',
  proposerModelId: 'anthropic.claude-3-haiku-20240307-v1:0',
  anomalyRowCap: 10_000_000,
  run: { maxBatchConcurrency: 10, batchSize: 500 },
  glue: { ...DEFAULT_GLUE },
  ingest: { maxHours: 12 },
  imports: { maxObjects: 100_000, copyConcurrency: 8, maxObjectsLogs: 5_000_000 },
  logs: { overlapMinutes: 60, archiveMaxBytes: 2 * 1024 ** 3, linesPerWorkerSecond: 4_500, targetMinutes: 120, flex: false },
  limits: { dataJobsUsd: 20 },
  athena: { heavyCutoffBytes: 200 * 1024 ** 3 },
  upload: { maxBytes: 2 ** 40 },
  openBuckets: [{ bucket: 'noaa-ghcn-pds', region: 'us-east-1' }],
  sourceAccounts: ['111122223333'],
  proofBucket: false,
};

export const TEST_APPS = [{ id: 'slack-ask', hosts: ['slack.com'] }, { id: 'github-route', hosts: ['api.github.com'] }];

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

function fakeCodes() {
  const code = () => lambda.Code.fromAsset(fakeApiAsset());
  return { apiCode: code(), mcpCode: code(), proposerCode: code(), arbiterCode: code(), executorCode: code(), scorerCode: code(), workerCode: code(), installerCode: code(), copierCode: code(), gateCode: code(), heavyQueryCode: code(), catchUpCode: code(), uploadProofCode: code(), devLoginCode: code(), costCheckCode: code() };
}

export interface Stacks {
  web: WebStack;
  foundation: FoundationStack;
  data: DataStack;
  control: ControlStack;
  ml: MlStack;
}

function buildTestMl(app: App, foundation: FoundationStack, data: DataStack): MlStack {
  return new MlStack(app, 'ceap-test-ml', {
    env,
    config: testConfig,
    key: foundation.key,
    artifacts: foundation.artifacts,
    featuresJobName: data.jobs.featuresJobName,
    trainJobName: data.jobs.trainJobName,
    scoreJobName: data.jobs.scoreJobName,
    brainJobName: data.jobs.brainJobName,
    programs: listRankedPrograms(),
    blockRunCode: lambda.Code.fromAsset(fakeApiAsset()),
    registrySyncCode: lambda.Code.fromAsset(fakeApiAsset()),
    endpointsCode: lambda.Code.fromAsset(fakeApiAsset()),
    recipeEventsCode: lambda.Code.fromAsset(fakeApiAsset()),
  });
}

export function buildStacks(app: App, config: StageConfig = testConfig): Stacks {
  const web = new WebStack(app, 'ceap-test-web', { env, config, distDir: fakeApiAsset() });
  const foundation = new FoundationStack(app, 'ceap-test-foundation', { env, config, webUrl: web.url });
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
    ...fakeCodes(),
    appsAsset: fakeApiAsset(),
    apps: TEST_APPS,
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
    web: buildWebAccess(web, foundation),
  });
  const ml = buildTestMl(app, foundation, data);
  return { web, foundation, data, control, ml };
}
