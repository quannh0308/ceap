import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { App } from 'aws-cdk-lib';
import { DEFAULT_BEDROCK_MODEL_ID, DEFAULT_BUDGET_USD, loadStageConfig, parseStageConfig, validateStage } from '../lib/stage-config';

const base = { account: '123456789012', region: 'eu-west-1', alarmEmail: 'ops@example.com' };

describe('validateStage', () => {
  test.each(['dev', 'd1', 'abcdefg1'])('accepts %s', (stage) => {
    expect(validateStage(stage)).toBe(stage);
  });

  test.each(['', 'd', 'abcdefgh1', 'Dev', '1dev', 'de-v', undefined])('rejects %s', (stage) => {
    expect(() => validateStage(stage)).toThrow('must match ^[a-z][a-z0-9]{1,7}$');
  });
});

describe('parseStageConfig', () => {
  test('applies the default budget and removal policy', () => {
    const config = parseStageConfig('dev', base);
    expect(config.monthlyBudgetUsd).toBe(DEFAULT_BUDGET_USD);
    expect(config.removal).toBe('retain');
    expect(config.bedrockModelId).toBe(DEFAULT_BEDROCK_MODEL_ID);
    expect(config.anomalyRowCap).toBe(10_000_000);
    expect(config.run).toEqual({ maxBatchConcurrency: 10, batchSize: 500 });
    expect(config.glue).toEqual({ maxWorkers: 10, rowsPerWorker: 2_000_000 });
  });

  test('reads every field', () => {
    const model = 'anthropic.claude-3-5-haiku-20241022-v1:0';
    const run = { maxBatchConcurrency: 4, batchSize: 100 };
    const glue = { maxWorkers: 20, rowsPerWorker: 1_000_000 };
    const config = parseStageConfig('dev', { ...base, monthlyBudgetUsd: 50, removal: 'destroy', bedrockModelId: model, anomalyRowCap: 5, run, glue });
    expect(config).toEqual({ stage: 'dev', ...base, monthlyBudgetUsd: 50, removal: 'destroy', bedrockModelId: model, proposerModelId: model, anomalyRowCap: 5, run, glue });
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
