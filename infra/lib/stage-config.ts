import * as fs from 'fs';
import * as path from 'path';
import { App } from 'aws-cdk-lib';

export const STAGE_RULE = /^[a-z][a-z0-9]{1,7}$/;
export const DEFAULT_BUDGET_USD = 20;
export const DEFAULT_ANOMALY_ROW_CAP = 10_000_000;
export const DEFAULT_BEDROCK_MODEL_ID = 'amazon.nova-lite-v1:0';
const MODEL_ID_RULE = /^[a-z0-9-]+\.[A-Za-z0-9.:-]+$/;

export interface StageConfig {
  stage: string;
  account: string;
  region: string;
  alarmEmail: string;
  monthlyBudgetUsd: number;
  removal: 'destroy' | 'retain';
  bedrockModelId: string;
  proposerModelId: string;
  anomalyRowCap: number;
  run: { maxBatchConcurrency: number; batchSize: number };
  glue: GlueConfig;
  ingest: { maxHours: number };
  imports: { maxObjects: number; copyConcurrency: number; maxObjectsLogs: number };
  logs: LogsConfig;
  /** computeUsd is the owner's all-compute budget a month; with none set no SageMaker, Bedrock batch or endpoint task starts. */
  limits: { dataJobsUsd: number; computeUsd?: number };
  /** sagemaker.fixtureTasks fits SageMaker candidates with the fixture task, which starts no job: a test stage setting. */
  sagemaker?: { fixtureTasks: boolean };
  athena: { heavyCutoffBytes: number };
  upload: { maxBytes: number };
  openBuckets: OpenBucket[];
  sourceAccounts: string[];
  proofBucket: boolean;
}

/** GlueConfig sizes Glue runs: rows per worker-second for each read (estimates until measured), the hours a run aims at, the worker cap. */
export interface GlueConfig {
  maxWorkers: number;
  rowsPerWorker: number;
  parquetRowsPerWorkerSecond: number;
  csvRowsPerWorkerSecond: number;
  tableRowsPerWorkerSecond: number;
  targetHours: number;
}

/** LogsConfig bounds the log runs: the overlap a late file may arrive in, the archive cap and the job rate in lines. */
export interface LogsConfig {
  overlapMinutes: number;
  archiveMaxBytes: number;
  linesPerWorkerSecond: number;
  targetMinutes: number;
  flex: boolean;
}

export interface OpenBucket {
  bucket: string;
  region: string;
}

export const DEFAULT_RUN = { maxBatchConcurrency: 10, batchSize: 500 };
export const DEFAULT_GLUE: GlueConfig = {
  maxWorkers: 10,
  rowsPerWorker: 2_000_000,
  parquetRowsPerWorkerSecond: 30_000,
  csvRowsPerWorkerSecond: 7_700,
  tableRowsPerWorkerSecond: 50_000,
  targetHours: 2,
};
export const DEFAULT_INGEST_MAX_HOURS = 12;
export const DEFAULT_IMPORTS = { maxObjects: 100_000, copyConcurrency: 8, maxObjectsLogs: 5_000_000 };
export const DEFAULT_LOGS: LogsConfig = { overlapMinutes: 60, archiveMaxBytes: 2 * 1024 ** 3, linesPerWorkerSecond: 4_500, targetMinutes: 120, flex: false };
const BUCKET_RULE = /^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$/;
const REGION_RULE = /^[a-z]{2}(-[a-z]+)+-\d$/;

function readOpenBuckets(raw: Record<string, unknown>): OpenBucket[] {
  const value = raw.openBuckets ?? [];
  const ok = (b: unknown): b is OpenBucket =>
    typeof b === 'object' && b !== null && BUCKET_RULE.test(String((b as OpenBucket).bucket)) && REGION_RULE.test(String((b as OpenBucket).region));
  if (!Array.isArray(value) || !value.every(ok)) {
    throw new Error('stage config openBuckets must be a list of {"bucket", "region"}');
  }
  return value.map((b) => ({ bucket: b.bucket, region: b.region }));
}

function readAccounts(raw: Record<string, unknown>): string[] {
  const value = raw.sourceAccounts ?? [];
  if (!Array.isArray(value) || !value.every((a) => typeof a === 'string' && /^\d{12}$/.test(a))) {
    throw new Error('stage config sourceAccounts must be a list of 12-digit account ids');
  }
  return value as string[];
}

export function validateStage(stage: string | undefined): string {
  if (!stage || !STAGE_RULE.test(stage)) {
    throw new Error(`stage "${stage ?? ''}" must match ${STAGE_RULE.source}`);
  }
  return stage;
}

function requireText(raw: Record<string, unknown>, key: string, rule: RegExp): string {
  const value = raw[key];
  if (typeof value !== 'string' || !rule.test(value)) {
    throw new Error(`stage config ${key} must match ${rule.source}`);
  }
  return value;
}

function readBudget(raw: Record<string, unknown>): number {
  const value = raw.monthlyBudgetUsd ?? DEFAULT_BUDGET_USD;
  if (typeof value !== 'number' || !(value > 0)) {
    throw new Error('stage config monthlyBudgetUsd must be a positive number');
  }
  return value;
}

function readRemoval(raw: Record<string, unknown>): 'destroy' | 'retain' {
  const value = raw.removal ?? 'retain';
  if (value !== 'destroy' && value !== 'retain') {
    throw new Error('stage config removal must be "destroy" or "retain"');
  }
  return value;
}

function readModelId(raw: Record<string, unknown>, key = 'bedrockModelId'): string {
  const value = raw[key] ?? raw.bedrockModelId ?? DEFAULT_BEDROCK_MODEL_ID;
  if (typeof value !== 'string' || !MODEL_ID_RULE.test(value)) {
    throw new Error(`stage config ${key} must match ${MODEL_ID_RULE.source}`);
  }
  return value;
}

function readHours(raw: Record<string, unknown>): number {
  const value = ((raw.glue ?? {}) as Record<string, unknown>).targetHours ?? DEFAULT_GLUE.targetHours;
  if (typeof value !== 'number' || !(value > 0 && value <= 24)) {
    throw new Error('stage config glue.targetHours must be a number of hours over 0 and at most 24');
  }
  return value;
}

function readCount(raw: Record<string, unknown>, group: string, key: string, fallback: number): number {
  const section = (raw[group] ?? {}) as Record<string, unknown>;
  const value = section[key] ?? fallback;
  if (typeof value !== 'number' || !Number.isInteger(value) || value < 1) {
    throw new Error(`stage config ${group}.${key} must be a positive whole number`);
  }
  return value;
}

export const DEFAULT_HEAVY_CUTOFF_BYTES = 200 * 1024 ** 3;
const MIN_ATHENA_CUTOFF_BYTES = 10_000_000;

function readDataJobsUsd(raw: Record<string, unknown>, budget: number): number {
  const value = ((raw.limits ?? {}) as Record<string, unknown>).dataJobsUsd ?? budget;
  if (typeof value !== 'number' || !(value > 0)) {
    throw new Error('stage config limits.dataJobsUsd must be a positive number');
  }
  return value;
}

function readComputeUsd(raw: Record<string, unknown>): number | undefined {
  const value = ((raw.limits ?? {}) as Record<string, unknown>).computeUsd;
  if (value === undefined) {
    return undefined;
  }
  if (typeof value !== 'number' || !(value > 0)) {
    throw new Error('stage config limits.computeUsd must be a positive number, or left out so no SageMaker task starts');
  }
  return value;
}

function readSageMaker(raw: Record<string, unknown>): { fixtureTasks: boolean } | undefined {
  if (raw.sagemaker === undefined) {
    return undefined;
  }
  return { fixtureTasks: readFlag((raw.sagemaker as Record<string, unknown>).fixtureTasks, 'sagemaker.fixtureTasks') };
}

/** computeEnv is the stage compute budget as the gate reads it; empty when the owner set none. */
export function computeEnv(config: StageConfig): Record<string, string> {
  return config.limits.computeUsd === undefined ? {} : { CEAP_COMPUTE_USD: String(config.limits.computeUsd) };
}

function readHeavyCutoff(raw: Record<string, unknown>): number {
  const value = ((raw.athena ?? {}) as Record<string, unknown>).heavyCutoffBytes ?? DEFAULT_HEAVY_CUTOFF_BYTES;
  if (typeof value !== 'number' || !Number.isInteger(value) || value < MIN_ATHENA_CUTOFF_BYTES) {
    throw new Error('stage config athena.heavyCutoffBytes must be a whole number of at least 10,000,000');
  }
  return value;
}

/** An upload in parts takes files over 1 GiB up to this cap; S3 holds at most 10,000 parts of 5 GiB. */
export const DEFAULT_UPLOAD_MAX_BYTES = 2 ** 40;
const MULTIPART_MAX_BYTES = 10_000 * 5 * 2 ** 30;

function readUploadMax(raw: Record<string, unknown>): number {
  const value = ((raw.upload ?? {}) as Record<string, unknown>).maxBytes ?? DEFAULT_UPLOAD_MAX_BYTES;
  if (typeof value !== 'number' || !Number.isInteger(value) || value <= 2 ** 30 || value > MULTIPART_MAX_BYTES) {
    throw new Error('stage config upload.maxBytes must be a whole number over 1 GiB and at most 10,000 parts of 5 GiB');
  }
  return value;
}

function readRowCap(raw: Record<string, unknown>): number {
  const value = raw.anomalyRowCap ?? DEFAULT_ANOMALY_ROW_CAP;
  if (typeof value !== 'number' || !Number.isInteger(value) || value < 1) {
    throw new Error('stage config anomalyRowCap must be a positive whole number');
  }
  return value;
}

function readLogs(raw: Record<string, unknown>): LogsConfig {
  return {
    overlapMinutes: readCount(raw, 'logs', 'overlapMinutes', DEFAULT_LOGS.overlapMinutes),
    archiveMaxBytes: readCount(raw, 'logs', 'archiveMaxBytes', DEFAULT_LOGS.archiveMaxBytes),
    linesPerWorkerSecond: readCount(raw, 'logs', 'linesPerWorkerSecond', DEFAULT_LOGS.linesPerWorkerSecond),
    targetMinutes: readCount(raw, 'logs', 'targetMinutes', DEFAULT_LOGS.targetMinutes),
    flex: readFlag(((raw.logs ?? {}) as Record<string, unknown>).flex, 'logs.flex'),
  };
}

function readFlag(value: unknown, name: string): boolean {
  if (value !== undefined && typeof value !== 'boolean') {
    throw new Error(`stage config ${name} must be true or false`);
  }
  return value === true;
}

/** proofBucketName is the dev bucket the billion-line proof writes to; it reads as an open bucket. */
export function proofBucketName(stage: string, account: string): string {
  return `ceap-${stage}-proof-${account}`;
}

export function parseStageConfig(stage: string, raw: Record<string, unknown>): StageConfig {
  return {
    stage: validateStage(stage),
    account: requireText(raw, 'account', /^\d{12}$/),
    region: requireText(raw, 'region', /^[a-z]{2}(-[a-z]+)+-\d$/),
    alarmEmail: requireText(raw, 'alarmEmail', /^[^@\s]+@[^@\s]+\.[^@\s]+$/),
    monthlyBudgetUsd: readBudget(raw),
    removal: readRemoval(raw),
    bedrockModelId: readModelId(raw),
    proposerModelId: readModelId(raw, 'proposerModelId'),
    anomalyRowCap: readRowCap(raw),
    run: {
      maxBatchConcurrency: readCount(raw, 'run', 'maxBatchConcurrency', DEFAULT_RUN.maxBatchConcurrency),
      batchSize: readCount(raw, 'run', 'batchSize', DEFAULT_RUN.batchSize),
    },
    glue: {
      maxWorkers: readCount(raw, 'glue', 'maxWorkers', DEFAULT_GLUE.maxWorkers),
      rowsPerWorker: readCount(raw, 'glue', 'rowsPerWorker', DEFAULT_GLUE.rowsPerWorker),
      parquetRowsPerWorkerSecond: readCount(raw, 'glue', 'parquetRowsPerWorkerSecond', DEFAULT_GLUE.parquetRowsPerWorkerSecond),
      csvRowsPerWorkerSecond: readCount(raw, 'glue', 'csvRowsPerWorkerSecond', DEFAULT_GLUE.csvRowsPerWorkerSecond),
      tableRowsPerWorkerSecond: readCount(raw, 'glue', 'tableRowsPerWorkerSecond', DEFAULT_GLUE.tableRowsPerWorkerSecond),
      targetHours: readHours(raw),
    },
    ingest: { maxHours: readCount(raw, 'ingest', 'maxHours', DEFAULT_INGEST_MAX_HOURS) },
    imports: {
      maxObjects: readCount(raw, 'imports', 'maxObjects', DEFAULT_IMPORTS.maxObjects),
      copyConcurrency: readCount(raw, 'imports', 'copyConcurrency', DEFAULT_IMPORTS.copyConcurrency),
      maxObjectsLogs: readCount(raw, 'imports', 'maxObjectsLogs', DEFAULT_IMPORTS.maxObjectsLogs),
    },
    logs: readLogs(raw),
    limits: { dataJobsUsd: readDataJobsUsd(raw, readBudget(raw)), computeUsd: readComputeUsd(raw) },
    sagemaker: readSageMaker(raw),
    athena: { heavyCutoffBytes: readHeavyCutoff(raw) },
    upload: { maxBytes: readUploadMax(raw) },
    openBuckets: [...readOpenBuckets(raw), ...readProofBucket(stage, raw)],
    sourceAccounts: readAccounts(raw),
    proofBucket: readFlag(raw.proofBucket, 'proofBucket'),
  };
}

function readProofBucket(stage: string, raw: Record<string, unknown>): OpenBucket[] {
  if (!readFlag(raw.proofBucket, 'proofBucket')) {
    return [];
  }
  return [{ bucket: proofBucketName(stage, String(raw.account)), region: String(raw.region) }];
}

export function loadStageConfig(app: App): StageConfig {
  const stage = validateStage(app.node.tryGetContext('stage'));
  const dir = app.node.tryGetContext('stagesDir') ?? path.join(__dirname, '..', 'stages');
  const file = path.join(dir, `${stage}.json`);
  if (!fs.existsSync(file)) {
    throw new Error(`stage config ${file} not found; copy stages/example.json`);
  }
  return parseStageConfig(stage, JSON.parse(fs.readFileSync(file, 'utf8')));
}
