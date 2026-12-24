import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { App } from 'aws-cdk-lib';
import { DEFAULT_BEDROCK_MODEL_ID, DEFAULT_BUDGET_USD, DEFAULT_GLUE, computeEnv, loadStageConfig, parseStageConfig, validateStage } from '../lib/stage-config';

const base = { account: '123456789012', region: 'eu-west-1', alarmEmail: 'ops@example.com' };

const LOGS = { overlapMinutes: 30, archiveMaxBytes: 1_000_000, linesPerWorkerSecond: 40_000, targetMinutes: 20, flex: true };

describe('validateStage', () => {
  test.each(['dev', 'd1', 'abcdefg1'])('accepts %s', (stage) => {
    expect(validateStage(stage)).toBe(stage);
  });

  test.each(['', 'd', 'abcdefgh1', 'Dev', '1dev', 'de-v', undefined])('rejects %s', (stage) => {
    expect(() => validateStage(stage)).toThrow('must match ^[a-z][a-z0-9]{1,7}$');
  });
});

test('glue.targetHours takes part of an hour', () => {
  expect(parseStageConfig('dev', { ...base, glue: { targetHours: 0.25 } }).glue.targetHours).toBe(0.25);
  expect(() => parseStageConfig('dev', { ...base, glue: { targetHours: 0 } })).toThrow('glue.targetHours');
});

test('a proof bucket reads as an open bucket of the stage', () => {
  const config = parseStageConfig('dev', { ...base, proofBucket: true });
  expect(config.proofBucket).toBe(true);
  expect(config.openBuckets).toEqual([{ bucket: 'ceap-dev-proof-123456789012', region: 'eu-west-1' }]);
  expect(() => parseStageConfig('dev', { ...base, proofBucket: 'yes' })).toThrow('proofBucket must be true or false');
  expect(() => parseStageConfig('dev', { ...base, logs: { flex: 1 } })).toThrow('logs.flex must be true or false');
});

describe('parseStageConfig', () => {
  test('applies the default budget and removal policy', () => {
    const config = parseStageConfig('dev', base);
    expect(config.monthlyBudgetUsd).toBe(DEFAULT_BUDGET_USD);
    expect(config.removal).toBe('retain');
    expect(config.bedrockModelId).toBe(DEFAULT_BEDROCK_MODEL_ID);
    expect(config.anomalyRowCap).toBe(10_000_000);
    expect(config.run).toEqual({ maxBatchConcurrency: 10, batchSize: 500 });
    expect([config.glue, config.ingest]).toEqual([DEFAULT_GLUE, { maxHours: 12 }]);
    expect(parseStageConfig('dev', base)).toEqual(expect.objectContaining({ imports: { maxObjects: 100_000, copyConcurrency: 8, maxObjectsLogs: 5_000_000 }, logs: { overlapMinutes: 60, archiveMaxBytes: 2 * 1024 ** 3, linesPerWorkerSecond: 4_500, targetMinutes: 120, flex: false }, limits: { dataJobsUsd: 20 }, athena: { heavyCutoffBytes: 200 * 1024 ** 3 }, upload: { maxBytes: 2 ** 40 }, openBuckets: [], sourceAccounts: [], proofBucket: false }));
  });

  test('reads every field', () => {
    const model = 'anthropic.claude-3-5-haiku-20241022-v1:0';
    const run = { maxBatchConcurrency: 4, batchSize: 100 };
    const [glue, ingest] = [{ maxWorkers: 20, rowsPerWorker: 1_000_000, parquetRowsPerWorkerSecond: 130_000, csvRowsPerWorkerSecond: 5_000, tableRowsPerWorkerSecond: 60_000, targetHours: 1 }, { maxHours: 6 }];
    const imports = { maxObjects: 50, copyConcurrency: 2, maxObjectsLogs: 1000 };
    const openBuckets = [{ bucket: 'noaa-ghcn-pds', region: 'us-east-1' }];
    const sourceAccounts = ['111122223333'];
    const config = parseStageConfig('dev', { ...base, monthlyBudgetUsd: 50, removal: 'destroy', bedrockModelId: model, anomalyRowCap: 5, run, glue, ingest, imports, logs: LOGS, openBuckets, sourceAccounts, limits: { dataJobsUsd: 30 }, athena: { heavyCutoffBytes: 50_000_000 }, upload: { maxBytes: 2 ** 41 } });
    expect(config).toEqual({ stage: 'dev', ...base, monthlyBudgetUsd: 50, removal: 'destroy', bedrockModelId: model, proposerModelId: model, anomalyRowCap: 5, run, glue, ingest, imports, logs: LOGS, openBuckets, sourceAccounts, proofBucket: false, limits: { dataJobsUsd: 30 }, athena: { heavyCutoffBytes: 50_000_000 }, upload: { maxBytes: 2 ** 41 } });
  });

  test.each([
    ['account', { ...base, account: '12' }],
    ['region', { ...base, region: 'mars' }],
    ['alarmEmail', { ...base, alarmEmail: 'nobody' }],
    ['monthlyBudgetUsd', { ...base, monthlyBudgetUsd: 0 }],
    ['removal', { ...base, removal: 'keep' }],
    ['bedrockModelId', { ...base, bedrockModelId: 'claude' }],
    ['anomalyRowCap', { ...base, anomalyRowCap: 1.5 }],
    ['run.batchSize', { ...base, run: { batchSize: 0 } }],
    ['glue.maxWorkers', { ...base, glue: { maxWorkers: 'ten' } }],
    ['ingest.maxHours', { ...base, ingest: { maxHours: 0 } }],
    ['imports.copyConcurrency', { ...base, imports: { copyConcurrency: 0 } }],
    ['openBuckets', { ...base, openBuckets: [{ bucket: 'Bad Bucket', region: 'us-east-1' }] }],
    ['openBuckets', { ...base, openBuckets: 'noaa' }],
    ['sourceAccounts', { ...base, sourceAccounts: ['12'] }],
  ])('rejects a bad %s', (key, raw) => {
    expect(() => parseStageConfig('dev', raw)).toThrow(key);
  });
});

describe('loadStageConfig', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ceap-stages-'));
  fs.writeFileSync(path.join(dir, 'dev.json'), JSON.stringify(base));

  test('reads the stage file named by the stage context', () => {
    const app = new App({ context: { stage: 'dev', stagesDir: dir } });
    expect(loadStageConfig(app).account).toBe('123456789012');
  });

  test('fails when the stage file is missing', () => {
    const app = new App({ context: { stage: 'qa', stagesDir: dir } });
    expect(() => loadStageConfig(app)).toThrow('not found');
  });

  test('fails on a bad stage before reading any file', () => {
    const app = new App({ context: { stage: 'Bad-Stage', stagesDir: dir } });
    expect(() => loadStageConfig(app)).toThrow('must match');
  });

  test('the committed example config is valid', () => {
    const app = new App({ context: { stage: 'example' } });
    expect(loadStageConfig(app).stage).toBe('example');
  });
});

test.each([
  ['limits.dataJobsUsd', { ...base, limits: { dataJobsUsd: 0 } }],
  ['athena.heavyCutoffBytes', { ...base, athena: { heavyCutoffBytes: 5 } }],
  ['upload.maxBytes', { ...base, upload: { maxBytes: 2 ** 30 } }],
  ['upload.maxBytes', { ...base, upload: { maxBytes: 2 ** 46 } }],
])('rejects a bad %s', (key, raw) => {
  expect(() => parseStageConfig('dev', raw)).toThrow(key);
});

test('parseStageConfig rejects a bad logs setting', () => {
  expect(() => parseStageConfig('dev', { ...base, logs: { overlapMinutes: 0 } })).toThrow('logs.overlapMinutes');
});

describe('the stage compute budget', () => {
  test('is the owner figure when set and absent when not, so no SageMaker task starts', () => {
    expect(parseStageConfig('dev', { ...base, limits: { dataJobsUsd: 30, computeUsd: 150 } }).limits).toEqual({ dataJobsUsd: 30, computeUsd: 150 });
    const none = parseStageConfig('dev', base);
    expect(none.limits.computeUsd).toBeUndefined();
    expect(computeEnv(none)).toEqual({});
    expect(computeEnv(parseStageConfig('dev', { ...base, limits: { computeUsd: 7.5 } }))).toEqual({ CEAP_COMPUTE_USD: '7.5' });
  });

  test.each([0, -1, 'ten'])('refuses %p', (value) => {
    expect(() => parseStageConfig('dev', { ...base, limits: { computeUsd: value } })).toThrow('limits.computeUsd');
  });

  test('turns fixture tasks on only when the stage says so', () => {
    expect(parseStageConfig('dev', base).sagemaker).toBeUndefined();
    expect(parseStageConfig('dev', { ...base, sagemaker: { fixtureTasks: true } }).sagemaker).toEqual({ fixtureTasks: true });
    expect(() => parseStageConfig('dev', { ...base, sagemaker: { fixtureTasks: 'yes' } })).toThrow('sagemaker.fixtureTasks');
  });
});
