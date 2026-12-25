import * as path from 'path';
import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as glue from 'aws-cdk-lib/aws-glue';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as assets from 'aws-cdk-lib/aws-s3-assets';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import { Construct } from 'constructs';
import { gateArn, gateJson, gatedArgs, settleJson } from './gate-state';
import { grantGlueRuns } from './glue-run';
import { GLUE_VERSION, JOBS_DIR, SKLEARN, TABLE_CATALOG, stateTableName } from './ingest-jobs';
import { ROOT_UNIT } from './owner-unit';
import { StageConfig } from './stage-config';
import { WORDS_PROFILE, WORDS_MODEL, ASK_PROFILE_REGIONS } from './understanding';

export const TEXT_EMBED_MODEL = 'amazon.titan-embed-text-v2:0';
export const MEDIA_EMBED_MODEL = 'amazon.nova-2-multimodal-embeddings-v1:0';
export const LANGUAGE_DETECTOR = 'lingua-language-detector==2.1.1';
/** BOTO3 is pinned because the Glue image's boto3 has no async invoke. */
export const BOTO3 = 'boto3==1.44.22';
export const EMBED_PREFIX = 'embed/';
export const EMBED_RUN_MINUTES = 120;
export const BATCH_TIMEOUT_HOURS = 24;
export const BATCH_POLL_SECONDS = 120;
export const PATTERNS_FILE = path.join(__dirname, '..', '..', 'services', 'internal', 'ingest', 'personal', 'patterns.json');
const PREFIX = "'embed/' & $in.family & '/' & $in.runId & '/'";

export interface EmbedJobProps {
  config: StageConfig;
}

export function embedJobName(config: StageConfig): string {
  return `ceap-${config.stage}-embed`;
}

export function embedMachineName(config: StageConfig): string {
  return `ceap-${config.stage}-embed`;
}

export function bedrockBatchRoleName(config: StageConfig): string {
  return `ceap-${config.stage}-bedrock-batch`;
}

function artifactsBucketName(config: StageConfig): string {
  return `ceap-${config.stage}-artifacts-${config.account}`;
}

function landingBucketName(config: StageConfig): string {
  return `ceap-${config.stage}-landing-${config.account}`;
}

function stageKeyAccess(config: StageConfig, actions: string[]): iam.PolicyStatement {
  return new iam.PolicyStatement({
    actions, resources: [`arn:aws:kms:${config.region}:${config.account}:key/*`],
    conditions: { 'ForAnyValue:StringEquals': { 'kms:ResourceAliases': `alias/ceap-${config.stage}` } },
  });
}

/**
 * EmbedJob is the embedding job: a Glue job with two steps and the state machine between them. prepare masks personal
 * values, hashes each value and reads the family's cache, embeds small sets with InvokeModel and video longer than 30 s
 * with async segmentation, and writes batch files for large sets; the machine runs each batch file as a Bedrock batch
 * job under the compute budget and waits for it; collect reads the batch output, fills the cache and writes the e_
 * vectors, the column facts and the embedding_share drift items under embed/<family>/<runId>/.
 */
export class EmbedJob extends Construct {
  readonly jobName: string;
  readonly machine: sfn.StateMachine;
  readonly batchRole: iam.Role;

  constructor(scope: Construct, id: string, readonly props: EmbedJobProps) {
    super(scope, id);
    const { config } = props;
    const glueRole = iam.Role.fromRoleName(this, 'GlueRole', `ceap-${config.stage}-glue-${config.region}`);
    this.batchRole = this.createBatchRole(config);
    this.jobName = this.createJob(config, glueRole);
    this.grantJob(config, glueRole);
    this.machine = this.createMachine(config);
  }

  private createBatchRole(config: StageConfig): iam.Role {
    const role = new iam.Role(this, 'BatchRole', {
      roleName: bedrockBatchRoleName(config),
      assumedBy: new iam.ServicePrincipal('bedrock.amazonaws.com', { conditions: { StringEquals: { 'aws:SourceAccount': config.account } } }),
    });
    const bucket = artifactsBucketName(config);
    role.addToPolicy(new iam.PolicyStatement({ actions: ['s3:GetObject', 's3:PutObject'], resources: [`arn:aws:s3:::${bucket}/${EMBED_PREFIX}*`] }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['s3:ListBucket'], resources: [`arn:aws:s3:::${bucket}`], conditions: { StringLike: { 's3:prefix': [`${EMBED_PREFIX}*`] } } }));
    role.addToPolicy(stageKeyAccess(config, ['kms:Decrypt', 'kms:GenerateDataKey']));
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Bedrock batch jobs read and write only the embed/ prefix; the stage key is matched by its alias.' });
    return role;
  }

  private createJob(config: StageConfig, role: iam.IRole): string {
    const script = new assets.Asset(this, 'Script', { path: path.join(JOBS_DIR, 'glue', 'embed.py') });
    const library = new assets.Asset(this, 'Library', { path: path.join(JOBS_DIR, 'src'), exclude: ['**/__pycache__', '**/*.pyc'] });
    const patterns = new assets.Asset(this, 'Patterns', { path: PATTERNS_FILE });
    [script, library, patterns].forEach((a) => a.grantRead(role));
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'The Glue role reads the job code from the CDK asset objects CDK grants.' });
    const name = embedJobName(config);
    const job = new glue.CfnJob(this, 'Job', {
      name,
      role: role.roleArn,
      glueVersion: GLUE_VERSION,
      command: { name: 'glueetl', pythonVersion: '3', scriptLocation: script.s3ObjectUrl },
      workerType: 'G.1X',
      numberOfWorkers: 2,
      timeout: EMBED_RUN_MINUTES,
      maxRetries: 0,
      executionProperty: { maxConcurrentRuns: 10 },
      securityConfiguration: `ceap-${config.stage}-glue`,
      defaultArguments: {
        '--datalake-formats': 'iceberg',
        '--extra-py-files': library.s3ObjectUrl,
        '--personal_patterns': patterns.s3ObjectUrl,
        '--additional-python-modules': `${SKLEARN},${LANGUAGE_DETECTOR},${BOTO3}`,
        '--catalog': TABLE_CATALOG,
        '--catalog_id': `${config.account}:${TABLE_CATALOG}/ceap-${config.stage}-tables`,
        '--warehouse': `s3://${artifactsBucketName(config)}/warehouse/`,
        '--artifacts_bucket': artifactsBucketName(config),
        '--state_table': stateTableName(config),
        '--enable-metrics': 'true', '--enable-continuous-cloudwatch-log': 'true',
      },
    });
    for (const rule of ['AwsSolutions-GL1', 'AwsSolutions-GL3']) {
      Validations.of(job).acknowledge({ id: rule, reason: 'The job uses the stage Glue security configuration by name; it encrypts logs, S3 and bookmarks with the stage key.' });
    }
    return name;
  }

  private grantJob(config: StageConfig, role: iam.IRole): void {
    const arn = (service: string, resource: string, region = config.region) => `arn:aws:${service}:${region}:${config.account}:${resource}`;
    const bucket = artifactsBucketName(config);
    const policy = new iam.Policy(this, 'GluePolicy', {
      statements: [
        new iam.PolicyStatement({ actions: ['s3:GetObject', 's3:PutObject'], resources: [`arn:aws:s3:::${bucket}/${EMBED_PREFIX}*`] }),
        new iam.PolicyStatement({ actions: ['s3:ListBucket'], resources: [`arn:aws:s3:::${bucket}`], conditions: { StringLike: { 's3:prefix': [`${EMBED_PREFIX}*`] } } }),
        new iam.PolicyStatement({ sid: 'ReadObjectsInPlace', actions: ['s3:GetObject'], resources: [`arn:aws:s3:::${landingBucketName(config)}/*`, `arn:aws:s3:::${bucket}/*`] }),
        new iam.PolicyStatement({
          actions: ['bedrock:InvokeModel', 'bedrock:StartAsyncInvoke'],
          resources: [
            `arn:aws:bedrock:${config.region}::foundation-model/${TEXT_EMBED_MODEL}`,
            `arn:aws:bedrock:${config.region}::foundation-model/${MEDIA_EMBED_MODEL}`,
            arn('bedrock', `inference-profile/${WORDS_PROFILE}`),
            ...ASK_PROFILE_REGIONS.map((r) => `arn:aws:bedrock:${r}::foundation-model/${WORDS_MODEL}`),
          ],
        }),
        new iam.PolicyStatement({ sid: 'AsyncInvoke', actions: ['bedrock:InvokeModel', 'bedrock:GetAsyncInvoke'], resources: [arn('bedrock', 'async-invoke/*')] }),
        new iam.PolicyStatement({
          actions: ['dynamodb:UpdateItem'], resources: [arn('dynamodb', `table/${stateTableName(config)}`)],
          conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['COST#*'] } },
        }),
        stageKeyAccess(config, ['kms:Decrypt', 'kms:GenerateDataKey']),
      ],
    });
    policy.attachToRole(role);
    Validations.of(policy).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'The embed job writes only embed/, reads objects in place in the stage buckets, polls its own async invocations and adds only COST# items.' });
  }

  private createMachine(config: StageConfig): sfn.StateMachine {
    const name = embedMachineName(config);
    const logGroup = new logs.LogGroup(this, 'Logs', { logGroupName: `/aws/vendedlogs/states/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: RemovalPolicy.DESTROY });
    const machine = new sfn.StateMachine(this, 'Machine', {
      stateMachineName: name,
      definitionBody: sfn.DefinitionBody.fromString(JSON.stringify(buildEmbedDefinition(config, this.jobName, this.batchRole.roleArn))),
      timeout: Duration.hours(BATCH_TIMEOUT_HOURS + 6),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: false },
    });
    grantGlueRuns(machine.role, config, [this.jobName]);
    const bucket = artifactsBucketName(config);
    machine.addToRolePolicy(new iam.PolicyStatement({ actions: ['lambda:InvokeFunction'], resources: [gateArn(config)] }));
    machine.addToRolePolicy(new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [`arn:aws:s3:::${bucket}/${EMBED_PREFIX}*`] }));
    machine.addToRolePolicy(stageKeyAccess(config, ['kms:Decrypt']));
    machine.addToRolePolicy(new iam.PolicyStatement({
      actions: ['bedrock:CreateModelInvocationJob'],
      resources: [
        `arn:aws:bedrock:${config.region}::foundation-model/${TEXT_EMBED_MODEL}`,
        `arn:aws:bedrock:${config.region}::foundation-model/${MEDIA_EMBED_MODEL}`,
        `arn:aws:bedrock:${config.region}:${config.account}:model-invocation-job/*`,
      ],
    }));
    machine.addToRolePolicy(new iam.PolicyStatement({
      actions: ['bedrock:GetModelInvocationJob', 'bedrock:StopModelInvocationJob'],
      resources: [`arn:aws:bedrock:${config.region}:${config.account}:model-invocation-job/*`],
    }));
    machine.addToRolePolicy(new iam.PolicyStatement({
      actions: ['iam:PassRole'], resources: [this.batchRole.roleArn],
      conditions: { StringEquals: { 'iam:PassedToService': 'bedrock.amazonaws.com' } },
    }));
    Validations.of(machine.role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Batch job ids are made by Bedrock, the plan sits under embed/, and X-Ray needs *.' });
    return machine;
  }
}

/** glueStep is one gated, waited run of the embed job's prepare or collect step. */
function glueStep(job: string, step: string, next: string): Record<string, unknown> {
  return {
    Type: 'Task',
    Resource: 'arn:aws:states:::glue:startJobRun.sync',
    Arguments: {
      JobName: job,
      Arguments: {
        '--step': step,
        '--family': '{% $in.family %}',
        '--run_id': '{% $in.runId %}',
        '--input': '{% $in.input %}',
        '--columns': '{% $in.columns %}',
        '--key_column': "{% $exists($in.keyColumn) ? $in.keyColumn : 'key' %}",
        '--ref_groups': "{% $exists($in.refGroups) ? $in.refGroups : '' %}",
        '--invoke_max': "{% $exists($in.invokeMax) ? $string($in.invokeMax) : '' %}",
        ...gatedArgs(`embed ${step}`),
      },
      Timeout: EMBED_RUN_MINUTES,
    },
    TimeoutSeconds: EMBED_RUN_MINUTES * 60 + 600,
    Catch: [{ ErrorEquals: ['States.ALL'], Next: 'Failed', Output: '{% $states.errorOutput %}' }],
    Next: next,
  };
}

function readObject(bucket: string, key: string, assign: Record<string, string>, next: string | null): Record<string, unknown> {
  return {
    Type: 'Task',
    Resource: 'arn:aws:states:::aws-sdk:s3:getObject',
    Arguments: { Bucket: bucket, Key: `{% ${PREFIX} & '${key}' %}` },
    Assign: assign,
    Output: "{% $parse($states.result.Body) %}",
    ...(next ? { Next: next } : { End: true }),
  };
}

type LambdaState = Record<string, unknown> & { Arguments: { Payload: Record<string, unknown> } };

/** settleBatch settles one batch job with its estimate; a Map item has its own reservation variable. */
function settleBatch(gate: string, next: string): Record<string, unknown> {
  const state = settleJson(gate, 'embed batch', '{% $job.estimateUsd %}', next) as LambdaState;
  state.Arguments.Payload.reservation = '{% $batchReservation %}';
  return state;
}

function reserveBatch(gate: string): Record<string, unknown> {
  const state = gateJson(gate, { step: 'embed batch', timeoutMinutes: BATCH_TIMEOUT_HOURS * 60, usd: '{% $states.input.estimateUsd %}' }, 'Start', 'BatchFailed') as LambdaState;
  state.Arguments.Payload.kind = 'bedrock_batch';
  return { ...state, Assign: { batchReservation: '{% $states.result.Payload.reservation %}', job: '{% $states.input %}' } };
}

function startBatch(batchRole: string): Record<string, unknown> {
  return {
    Type: 'Task',
    Resource: 'arn:aws:states:::aws-sdk:bedrock:createModelInvocationJob',
    Arguments: {
      JobName: '{% $job.jobName %}',
      RoleArn: batchRole,
      ModelId: '{% $job.model %}',
      InputDataConfig: { S3InputDataConfig: { S3Uri: '{% $job.input %}', S3InputFormat: 'JSONL' } },
      OutputDataConfig: { S3OutputDataConfig: { S3Uri: '{% $job.output %}' } },
      TimeoutDurationInHours: BATCH_TIMEOUT_HOURS,
    },
    Assign: { jobArn: '{% $states.result.JobArn %}' },
    Catch: [{ ErrorEquals: ['States.ALL'], Next: 'Release', Output: '{% $states.errorOutput %}' }],
    Next: 'Wait',
  };
}

function releaseBatch(gate: string): Record<string, unknown> {
  return {
    Type: 'Task', Resource: 'arn:aws:states:::lambda:invoke',
    Arguments: { FunctionName: gate, Payload: { op: 'release', reservation: '{% $batchReservation %}' } },
    Catch: [{ ErrorEquals: ['States.ALL'], Next: 'BatchFailed' }],
    Next: 'BatchFailed',
  };
}

/** buildBatchStates runs one batch file: reserve its estimate as bedrock_batch, start the job, poll, settle. */
function buildBatchStates(config: StageConfig, batchRole: string): Record<string, unknown> {
  const gate = gateArn(config);
  return {
    StartAt: 'Reserve',
    States: {
      Reserve: reserveBatch(gate),
      Start: startBatch(batchRole),
      Wait: { Type: 'Wait', Seconds: BATCH_POLL_SECONDS, Next: 'Poll' },
      Poll: {
        Type: 'Task',
        Resource: 'arn:aws:states:::aws-sdk:bedrock:getModelInvocationJob',
        Arguments: { JobIdentifier: '{% $jobArn %}' },
        Retry: [{ ErrorEquals: ['States.ALL'], IntervalSeconds: 10, BackoffRate: 2, MaxAttempts: 3 }],
        Next: 'Done',
      },
      Done: {
        Type: 'Choice',
        Choices: [
          { Condition: "{% $states.input.Status in ['Completed', 'PartiallyCompleted'] %}", Next: 'Settle' },
          { Condition: "{% $states.input.Status in ['Failed', 'Stopped', 'Expired'] %}", Next: 'BatchFailedSettle' },
        ],
        Default: 'Wait',
      },
      Settle: settleBatch(gate, 'Passed'),
      BatchFailedSettle: settleBatch(gate, 'BatchFailed'),
      Release: releaseBatch(gate),
      Passed: { Type: 'Pass', Output: "{% {'model': $job.model, 'records': $job.records, 'jobArn': $jobArn} %}", End: true },
      BatchFailed: { Type: 'Fail', Error: 'EmbedBatchFailed', Cause: 'a Bedrock batch embedding job did not complete' },
    },
  };
}

/** buildEmbedDefinition is the embed machine: prepare, read the plan, run each batch file, collect, read the result. */
export function buildEmbedDefinition(config: StageConfig, job: string, batchRole: string): Record<string, unknown> {
  const gate = gateArn(config);
  const bucket = artifactsBucketName(config);
  return {
    QueryLanguage: 'JSONata',
    Comment: 'Embed the text, image and video values of one run, through the cache, InvokeModel, async and Bedrock batch.',
    StartAt: 'Read',
    States: {
      Read: {
        Type: 'Pass',
        Assign: { in: '{% $states.input %}', unit: `{% $exists($states.input.unit) ? $states.input.unit : '${ROOT_UNIT}' %}` },
        Next: 'GatePrepare',
      },
      GatePrepare: gateJson(gate, { step: 'embed prepare', job, workers: 2, timeoutMinutes: EMBED_RUN_MINUTES }, 'Prepare', 'Failed'),
      Prepare: glueStep(job, 'prepare', 'ReadPlan'),
      ReadPlan: readObject(bucket, 'plan.json', { plan: '{% $parse($states.result.Body) %}' }, 'AnyBatch'),
      AnyBatch: {
        Type: 'Choice',
        Choices: [{ Condition: '{% $count($plan.batch) > 0 %}', Next: 'Batches' }],
        Default: 'GateCollect',
      },
      Batches: {
        Type: 'Map',
        Items: '{% $plan.batch %}',
        MaxConcurrency: 4,
        ItemProcessor: { ProcessorConfig: { Mode: 'INLINE' }, ...buildBatchStates(config, batchRole) },
        Assign: { batches: '{% $states.result %}' },
        Catch: [{ ErrorEquals: ['States.ALL'], Next: 'Failed', Output: '{% $states.errorOutput %}' }],
        Next: 'GateCollect',
      },
      GateCollect: gateJson(gate, { step: 'embed collect', job, workers: 2, timeoutMinutes: EMBED_RUN_MINUTES }, 'Collect', 'Failed'),
      Collect: glueStep(job, 'collect', 'ReadResult'),
      ReadResult: readObject(bucket, 'result.json', {}, null),
      Failed: { Type: 'Fail', Error: 'EmbedFailed', Cause: 'the embed job failed; the Glue run or the batch job names why' },
    },
  };
}
