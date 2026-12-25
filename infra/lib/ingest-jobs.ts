import * as path from 'path';
import { Duration, RemovalPolicy, SymlinkFollowMode, Validations } from 'aws-cdk-lib';
import * as glue from 'aws-cdk-lib/aws-glue';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as assets from 'aws-cdk-lib/aws-s3-assets';
import { Construct } from 'constructs';
import { proofBucketName, StageConfig } from './stage-config';
import { RECIPE_RUNS_PREFIX } from './foundation-stack';

/** SAGEMAKER_PREFIX holds the windows a SageMaker candidate trains on and the scores the judge step reads. */
export const SAGEMAKER_PREFIX = 'sagemaker/';

export const JOBS_DIR = path.join(__dirname, '..', '..', 'jobs');
/** JOBS_LIBRARY is the jobs package every Glue job imports; it follows the contracts link so the file contracts ship inside it. */
export const JOBS_LIBRARY: assets.AssetProps = { path: path.join(JOBS_DIR, 'src'), exclude: ['**/__pycache__', '**/*.pyc'], followSymlinks: SymlinkFollowMode.ALWAYS };
export const GLUE_VERSION = '5.0';
export const PROGRAM_MODULES = 'pyyaml==6.0.4';
export const GLUE_WORKERS = 2;
export const GLUE_TIMEOUT_MINUTES = 30;
export const GAPS_TIMEOUT_MINUTES = 25;
export const BRAIN_MODULES = 'xgboost==2.1.3';
export const LOG_MODULES = 'drain3==0.9.11';
/**
 * OBJECT_MODULES decode images (Pillow, pillow-heif for HEIF and AVIF) and video frames (PyAV) in the object set import.
 * pillow-heif is 1.9.0 here, not the jobs dev group's 1.0.0: this job decodes untrusted customer images, and 1.0.0 has
 * PYSEC-2026-2258 (a heap read past bounds on large dimensions, fixed in 1.3.0). Releases from 1.3.0 ship manylinux_2_28
 * wheels, which Glue 5.0 installs and the glibc 2.26 build host cannot, so the dev group keeps 1.0.0 for local tests only.
 */
export const OBJECT_MODULES = 'av==12.3.0,pillow==11.3.0,pillow-heif==1.9.0';
/** MIN_PILLOW_HEIF is the first pillow-heif release without PYSEC-2026-2258; the Glue module list never names one below it. */
export const MIN_PILLOW_HEIF = '1.3.0';
export const LOGWORK_PREFIX = 'logwork/';
export const LOGSTATE_PREFIX = 'logstate/';
export const LOGS_TIMEOUT_MINUTES = 120;
export const REPEAT_TIMEOUT_MINUTES = 60;
export const PROOF_DAYS = 7;
export const MONITOR_TIMEOUT_MINUTES = 30;
export const CUBE_PREFIX = 'CUBE#';
export const UPLOADS_PREFIX = 'uploads/';
export const IMPORTS_PREFIX = 'imports/';
export const SUMMARY_PREFIX = 'ingest/';
export const TABLE_CATALOG = 's3tablescatalog';
export const REPLAY_PREFIX = 'replay/';
export const FEATURES_PREFIX = 'features/';
export const MODELS_PREFIX = 'models/';
/** The judge reads what a slot app wrote; the slot role writes it, see slot-role.ts. */
export const SLOT_MODELS_READ = 'slot-models/';
export const TAXI_LANDING_KEY = 'taxi/taxi_trips.csv';
export const TAXI_DATASET_KEY = 'DATASET#taxi_trips';
export const CUBE_READY = 'CubeReady';
export const MODEL_RUN_PREFIX = 'MODELRUN#';
export const HYPOTHESES_PREFIX = 'hypotheses/';
export const STATSMODELS = 'statsmodels==0.14.4';
export const RUPTURES = 'ruptures==1.1.9';
export const SKLEARN = 'scikit-learn==1.5.2';
export const FINDER_MODULES: Record<string, string> = {
  profiles: '',
  'find-forecast': BRAIN_MODULES,
  'find-segments': SKLEARN,
  'find-anomalies': `${STATSMODELS},${SKLEARN}`,
  'find-changes': RUPTURES,
  hypotheses: '',
};
export const FINDER_TIMEOUT_MINUTES = 60;
export const RECIPE_JOB = 'recipe';
export const RECIPE_TRIAL_JOB = 'recipe-trial';
export const RECIPE_LISTS_JOB = 'recipe-lists';
export const TARGETS_PREFIX = 'TARGETS#';
/** A train block's weighted sample crosses the driver as Arrow batches, about 1 GB at 5,000,000 rows, as in the brain learn step. */
export const RECIPE_RESULT_SIZE = '8g';
export const RECIPE_MODULES = `${BRAIN_MODULES},${PROGRAM_MODULES},${SKLEARN}`;

export interface IngestJobsProps {
  config: StageConfig;
  key: kms.IKey;
  landing: s3.IBucket;
  artifacts: s3.IBucket;
  tableBucketArn: string;
  tableBucketName: string;
  personal: PersonalAccess;
}

export interface PersonalAccess {
  statements: iam.PolicyStatement[];
  args: Record<string, string>;
  probeStatements: iam.PolicyStatement[];
  probeArgs: Record<string, string>;
}

export class IngestJobs extends Construct {
  readonly role: iam.Role;
  readonly ingestRole: iam.Role;
  readonly probeRole: iam.Role;
  readonly ingestJobName: string;
  readonly profileJobName: string;
  readonly gapsJobName: string;
  readonly outcomesJobName: string;
  readonly replayJobName: string;
  readonly featuresJobName: string;
  readonly trainJobName: string;
  readonly scoreJobName: string;
  readonly taxiLoadJobName: string;
  readonly checksJobName: string;
  readonly brainJobName: string;
  readonly monitorJobName: string;
  readonly logsJobName: string;
  readonly cubeJobName: string;
  readonly finderJobNames: Record<string, string>;
  readonly recipeJobName: string;
  readonly recipeTrialJobName: string;
  readonly recipeListsJobName: string;
  readonly securityConfiguration: string;
  readonly library: assets.Asset;

  constructor(scope: Construct, id: string, props: IngestJobsProps) {
    super(scope, id);
    const { config } = props;
    this.role = this.createRole(props, 'Role', `ceap-${config.stage}-glue-${config.region}`, []);
    this.ingestRole = this.createIngestRole(props);
    const security = (this.securityConfiguration = this.createSecurityConfiguration(props));
    const library = (this.library = new assets.Asset(this, 'Library', JOBS_LIBRARY));
    [this.role, this.ingestRole].forEach((role) => library.grantRead(role));
    const args = {
      '--datalake-formats': 'iceberg',
      '--extra-py-files': library.s3ObjectUrl,
      '--catalog': TABLE_CATALOG,
      '--catalog_id': `${config.account}:${TABLE_CATALOG}/${props.tableBucketName}`,
      '--warehouse': props.artifacts.s3UrlForObject('warehouse/'),
      '--enable-metrics': 'true', '--enable-continuous-cloudwatch-log': 'true',
    };
    this.ingestJobName = this.createJob(config, 'ingest', { ...args, ...props.personal.args }, security, GLUE_TIMEOUT_MINUTES, this.ingestRole).ref;
    this.profileJobName = this.createJob(config, 'profile', args, security).ref;
    const logArgs = { ...args, ...props.personal.args, '--additional-python-modules': LOG_MODULES };
    this.logsJobName = this.createJob(config, 'logs', logArgs, security, LOGS_TIMEOUT_MINUTES, this.ingestRole).ref;
    this.probeRole = this.createProbeJob(props, args, security, library);
    const gapsArgs = { ...args, '--state_table': stateTableName(config), '--bus_name': busName(config), '--additional-python-modules': PROGRAM_MODULES };
    this.gapsJobName = this.createJob(config, 'gaps', gapsArgs, security, GAPS_TIMEOUT_MINUTES).ref;
    this.outcomesJobName = this.createJob(config, 'outcomes', gapsArgs, security).ref;
    const stateArgs = { ...args, '--state_table': stateTableName(config) };
    [this.checksJobName] = ['checks', 'rollup', 'status'].map((name) => this.createJob(config, name, stateArgs, security).ref);
    this.cubeJobName = this.createJob(config, 'cube', stateArgs, security, GLUE_TIMEOUT_MINUTES, this.ingestRole).ref;
    const brainArgs = { ...stateArgs, '--additional-python-modules': BRAIN_MODULES, '--code_version': readCodeVersion(this), '--artifacts_bucket': props.artifacts.bucketName };
    this.brainJobName = this.createJob(config, 'brain', brainArgs, security).ref;
    this.monitorJobName = this.createJob(config, 'monitor', { ...brainArgs, '--bus_name': busName(config) }, security, MONITOR_TIMEOUT_MINUTES).ref;
    const replayArgs = { ...gapsArgs, '--artifacts_bucket': props.artifacts.bucketName };
    [this.replayJobName, this.featuresJobName] = ['replay', 'features'].map((name) => this.createJob(config, name, replayArgs, security).ref);
    const scoreArgs = { ...replayArgs, '--additional-python-modules': `${PROGRAM_MODULES},xgboost==2.1.3` };
    this.trainJobName = this.createJob(config, 'train', { ...scoreArgs, '--code_version': readCodeVersion(this) }, security).ref;
    this.scoreJobName = this.createJob(config, 'score', { ...scoreArgs, '--bus_name': busName(config) }, security).ref;
    this.taxiLoadJobName = this.createJob(config, 'taxi-load', { ...args, '--landing_uri': props.landing.s3UrlForObject(TAXI_LANDING_KEY), '--state_table': stateTableName(config) }, security).ref;
    this.finderJobNames = this.createFinderJobs(props, { ...stateArgs, ...props.personal.args }, security);
    this.createProof(config, args, security);
    [this.recipeJobName, this.recipeTrialJobName, this.recipeListsJobName] = this.createRecipeJobs(props, brainArgs, security);
  }

  // createListsJob is the job that writes a score run's target list and rejects into the lake, in the personal bucket for person lists; it reads the run's snapshots and sets the lake counts on the list item.
  private createListsJob(props: IngestJobsProps, args: Record<string, string>, security: string): string {
    const { config } = props;
    this.ingestRole.addToPolicy(new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [props.artifacts.arnForObjects(`${RECIPE_RUNS_PREFIX}*`)] }));
    this.ingestRole.addToPolicy(new iam.PolicyStatement({
      actions: ['dynamodb:UpdateItem'],
      resources: [`arn:aws:dynamodb:${config.region}:${config.account}:table/${stateTableName(config)}`],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': [`${TARGETS_PREFIX}*`] } },
    }));
    const jobArgs = { ...args };
    delete jobArgs['--additional-python-modules'];
    return this.createJob(config, RECIPE_LISTS_JOB, jobArgs, security, GLUE_TIMEOUT_MINUTES, this.ingestRole).ref;
  }

  // createRecipeJobs are the Glue jobs of the recipe flows' heavy blocks, and the Flex one their experiment trials run on; both read and write run outputs under executions/ only.
  private createRecipeJobs(props: IngestJobsProps, args: Record<string, string>, security: string): [string, string, string] {
    this.role.addToPolicy(new iam.PolicyStatement({ actions: ['s3:GetObject', 's3:PutObject'], resources: [props.artifacts.arnForObjects(`${RECIPE_RUNS_PREFIX}*`)] }));
    this.role.addToPolicy(new iam.PolicyStatement({ sid: 'SageMakerWindows', actions: ['s3:PutObject', 's3:DeleteObject'], resources: [props.artifacts.arnForObjects(`${SAGEMAKER_PREFIX}*`)] }));
    this.role.addToPolicy(new iam.PolicyStatement({ sid: 'ListSageMakerWindows', actions: ['s3:ListBucket'], resources: [props.artifacts.bucketArn],
      conditions: { StringLike: { 's3:prefix': [`${SAGEMAKER_PREFIX}*`] } } }));
    const jobArgs = {
      ...args, '--additional-python-modules': RECIPE_MODULES, '--conf': `spark.driver.maxResultSize=${RECIPE_RESULT_SIZE}`,
      '--block_app_job': `ceap-${props.config.stage}-block-app`,
    };
    const trial = this.createJob(props.config, RECIPE_TRIAL_JOB, jobArgs, security);
    trial.executionClass = 'FLEX';
    const lists = this.createListsJob(props, { ...args, ...props.personal.args }, security);
    return [this.createJob(props.config, RECIPE_JOB, jobArgs, security).ref, trial.ref, lists];
  }

  private createIngestRole(props: IngestJobsProps): iam.Role {
    const role = this.createRole(props, 'IngestRole', ingestRoleName(props.config), props.personal.statements);
    allowVerify(role, props.config);
    allowLogs(role, props);
    return role;
  }

  private createFinderJobs(props: IngestJobsProps, args: Record<string, string>, security: string): Record<string, string> {
    const { config, artifacts } = props;
    this.ingestRole.addToPolicy(new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [artifacts.arnForObjects(`${HYPOTHESES_PREFIX}*`)] }));
    const table = `arn:aws:dynamodb:${config.region}:${config.account}:table/${stateTableName(config)}`;
    this.ingestRole.addToPolicy(new iam.PolicyStatement({
      actions: ['dynamodb:PutItem'], resources: [table], conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': [`${MODEL_RUN_PREFIX}*`] } },
    }));
    const base = { ...args, '--code_version': readCodeVersion(this), '--artifacts_bucket': artifacts.bucketName };
    return Object.fromEntries(Object.entries(FINDER_MODULES).map(([name, modules]) => {
      const jobArgs = modules ? { ...base, '--additional-python-modules': modules } : base;
      return [name, this.createJob(config, name, jobArgs, security, FINDER_TIMEOUT_MINUTES, this.ingestRole).ref];
    }));
  }

  // createProof is the dev bucket and the job that write repeated public logs for the billion-line proof.
  private createProof(config: StageConfig, args: Record<string, string>, security: string): void {
    if (!config.proofBucket) {
      return;
    }
    const bucket = new s3.Bucket(this, 'ProofBucket', {
      bucketName: proofBucketName(config.stage, config.account),
      encryption: s3.BucketEncryption.S3_MANAGED,
      blockPublicAccess: s3.BlockPublicAccess.BLOCK_ALL,
      enforceSSL: true,
      lifecycleRules: [{ expiration: Duration.days(PROOF_DAYS), abortIncompleteMultipartUploadAfter: Duration.days(1) }],
      removalPolicy: RemovalPolicy.DESTROY,
      autoDeleteObjects: true,
    });
    bucket.grantReadWrite(this.role);
    Validations.of(bucket).acknowledge({ id: 'AwsSolutions-S1', reason: 'The proof bucket holds copies of public logs for 7 days; it needs no access log.' });
    this.createJob(config, 'logs-repeat', { ...args, '--bucket': proofBucketName(config.stage, config.account) }, security, REPEAT_TIMEOUT_MINUTES);
  }

  private createProbeJob(props: IngestJobsProps, args: Record<string, string>, security: string, library: assets.Asset): iam.Role {
    const role = this.createRole(props, 'ProbeRole', probeRoleName(props.config), props.personal.probeStatements);
    library.grantRead(role);
    this.createJob(props.config, 'personal-probe', { ...args, ...props.personal.probeArgs }, security, GLUE_TIMEOUT_MINUTES, role);
    return role;
  }

  private createJob(config: StageConfig, name: string, args: Record<string, string>, security: string, timeout = GLUE_TIMEOUT_MINUTES, role = this.role): glue.CfnJob {
    const script = new assets.Asset(this, `${name}Script`, { path: path.join(JOBS_DIR, 'glue', `${name}.py`) });
    script.grantRead(role);
    return new glue.CfnJob(this, `${name}Job`, {
      name: `ceap-${config.stage}-${name}`,
      role: role.roleArn,
      glueVersion: GLUE_VERSION,
      command: { name: 'glueetl', pythonVersion: '3', scriptLocation: script.s3ObjectUrl },
      workerType: 'G.1X',
      numberOfWorkers: GLUE_WORKERS,
      timeout,
      maxRetries: 0,
      executionProperty: { maxConcurrentRuns: 10 },
      securityConfiguration: security,
      defaultArguments: args,
    });
  }

  private createSecurityConfiguration(props: IngestJobsProps): string {
    const name = `ceap-${props.config.stage}-glue`;
    new glue.CfnSecurityConfiguration(this, 'Security', {
      name,
      encryptionConfiguration: {
        s3Encryptions: [{ s3EncryptionMode: 'SSE-KMS', kmsKeyArn: props.key.keyArn }],
        cloudWatchEncryption: { cloudWatchEncryptionMode: 'SSE-KMS', kmsKeyArn: props.key.keyArn },
        jobBookmarksEncryption: { jobBookmarksEncryptionMode: 'CSE-KMS', kmsKeyArn: props.key.keyArn },
      },
    });
    return name;
  }

  private createRole(props: IngestJobsProps, id: string, roleName: string, extra: iam.PolicyStatement[]): iam.Role {
    const { config } = props;
    const role = new iam.Role(this, id, { roleName, assumedBy: new iam.ServicePrincipal('glue.amazonaws.com') });
    for (const statement of [...buildStorageStatements(props), ...buildCatalogStatements(props), ...buildRunStatements(config), ...extra]) {
      role.addToPolicy(statement);
    }
    Validations.of(role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason:
        'Wildcards are limited to the uploads/ prefix, the summary and replay prefixes, the stage table bucket tables, the personal table bucket tables (ingest role only), the Glue log groups and the asset objects CDK grants.',
    });
    return role;
  }
}

export function buildStorageStatements(props: IngestJobsProps): iam.PolicyStatement[] {
  return [
    new iam.PolicyStatement({
      actions: ['s3:GetObject'],
      resources: [props.landing.arnForObjects(`${UPLOADS_PREFIX}*`), props.landing.arnForObjects(`${IMPORTS_PREFIX}*`), props.landing.arnForObjects(TAXI_LANDING_KEY)],
    }),
    new iam.PolicyStatement({
      actions: ['s3:ListBucket'],
      resources: [props.landing.bucketArn],
      conditions: { StringLike: { 's3:prefix': [`${UPLOADS_PREFIX}*`, `${IMPORTS_PREFIX}*`, TAXI_LANDING_KEY, `${TAXI_LANDING_KEY}/*`] } },
    }),
    new iam.PolicyStatement({
      actions: ['s3:PutObject'],
      resources: [props.artifacts.arnForObjects(`${SUMMARY_PREFIX}*`)],
    }),
    new iam.PolicyStatement({
      actions: ['s3:PutObject'],
      resources: [props.artifacts.arnForObjects(`${REPLAY_PREFIX}*`)],
    }),
    new iam.PolicyStatement({
      actions: ['s3:GetObject', 's3:PutObject'],
      resources: [props.artifacts.arnForObjects(`${FEATURES_PREFIX}*`), props.artifacts.arnForObjects(`${MODELS_PREFIX}*`)],
    }),
    new iam.PolicyStatement({
      actions: ['s3:GetObject'],
      resources: [props.artifacts.arnForObjects(`${SLOT_MODELS_READ}*`)],
    }),
    new iam.PolicyStatement({
      actions: ['s3tables:*'],
      resources: [props.tableBucketArn, `${props.tableBucketArn}/table/*`],
    }),
    new iam.PolicyStatement({
      actions: ['kms:Decrypt', 'kms:GenerateDataKey', 'kms:Encrypt'],
      resources: [props.key.keyArn],
    }),
  ];
}

export function buildCatalogStatements(props: IngestJobsProps): iam.PolicyStatement[] {
  const { config } = props;
  const arn = (service: string, resource: string) => `arn:aws:${service}:${config.region}:${config.account}:${resource}`;
  const catalog = `${TABLE_CATALOG}/${props.tableBucketName}`;
  return [
    new iam.PolicyStatement({
      actions: ['glue:GetCatalog', 'glue:GetDatabase', 'glue:GetTable', 'glue:GetTables', 'glue:CreateTable', 'glue:UpdateTable'],
      resources: [
        arn('glue', 'catalog'),
        arn('glue', `catalog/${TABLE_CATALOG}`),
        arn('glue', `catalog/${catalog}`),
        arn('glue', `database/${catalog}/*`),
        arn('glue', `table/${catalog}/*`),
      ],
    }),
    new iam.PolicyStatement({ actions: ['lakeformation:GetDataAccess'], resources: ['*'] }),
    new iam.PolicyStatement({
      actions: ['logs:CreateLogGroup', 'logs:CreateLogStream', 'logs:PutLogEvents', 'logs:AssociateKmsKey'],
      resources: [arn('logs', 'log-group:/aws-glue/*')],
    }),
    new iam.PolicyStatement({
      actions: ['cloudwatch:PutMetricData'],
      resources: ['*'],
      conditions: { StringEquals: { 'cloudwatch:namespace': 'Glue' } },
    }),
  ];
}

export function recipeListsJobName(config: StageConfig): string {
  return `ceap-${config.stage}-${RECIPE_LISTS_JOB}`;
}

export function ingestRoleName(config: StageConfig): string {
  return `ceap-${config.stage}-glue-ingest-${config.region}`;
}

export function verifyName(config: StageConfig): string {
  return `ceap-${config.stage}-verify`;
}

// allowVerify lets the SHA-256 verify Lambda run as the ingest role, the one role that reads raw landed bytes.
function allowVerify(role: iam.Role, config: StageConfig): void {
  role.assumeRolePolicy?.addStatements(new iam.PolicyStatement({ actions: ['sts:AssumeRole'], principals: [new iam.ServicePrincipal('lambda.amazonaws.com')] }));
  const logs = `arn:aws:logs:${config.region}:${config.account}:log-group:/aws/lambda/${verifyName(config)}:*`;
  role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [logs] }));
  role.addToPolicy(new iam.PolicyStatement({ actions: ['xray:PutTraceSegments', 'xray:PutTelemetryRecords'], resources: ['*'] }));
}

export function logworkName(config: StageConfig): string {
  return `ceap-${config.stage}-logwork`;
}

export function logsJobName(config: StageConfig): string {
  return `ceap-${config.stage}-logs`;
}

/** allowLogs lets the ingest role, the only reader of raw lines, run the log job and the unpack and commit steps. */
function allowLogs(role: iam.Role, props: IngestJobsProps): void {
  const { config, landing } = props;
  role.addToPolicy(new iam.PolicyStatement({
    actions: ['s3:GetObject', 's3:PutObject', 's3:DeleteObject'],
    resources: [landing.arnForObjects(`${LOGWORK_PREFIX}*`), landing.arnForObjects(`${LOGSTATE_PREFIX}*`)],
  }));
  role.addToPolicy(new iam.PolicyStatement({
    actions: ['s3:ListBucket'], resources: [landing.bucketArn], conditions: { StringLike: { 's3:prefix': [`${LOGWORK_PREFIX}*`, `${LOGSTATE_PREFIX}*`] } },
  }));
  const table = `arn:aws:dynamodb:${config.region}:${config.account}:table/${stateTableName(config)}`;
  role.addToPolicy(new iam.PolicyStatement({
    actions: ['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:UpdateItem', 'dynamodb:BatchWriteItem'],
    resources: [table], conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['LOGBM#*', 'LOGFILE#*', 'LOGTPL#*'] } },
  }));
  const logs = `arn:aws:logs:${config.region}:${config.account}:log-group:/aws/lambda/${logworkName(config)}:*`;
  role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [logs] }));
}

export function probeRoleName(config: StageConfig): string {
  return `ceap-${config.stage}-glue-probe-${config.region}`;
}

export function stateTableName(config: StageConfig): string {
  return `ceap-${config.stage}-state`;
}

export function rollupJobName(config: StageConfig): string {
  return `ceap-${config.stage}-rollup`;
}

function readCodeVersion(scope: Construct): string {
  return String(scope.node.tryGetContext('version') ?? 'dev');
}

export function brainJobName(config: StageConfig): string {
  return `ceap-${config.stage}-brain`;
}

export function scoreJobName(config: StageConfig): string {
  return `ceap-${config.stage}-score`;
}

export function statusJobName(config: StageConfig): string {
  return `ceap-${config.stage}-status`;
}

export const HOME_PREFIXES = ['ROLLUP#*', 'STATUS#*', 'BRAIN#*', 'MODEL#*@*', `${CUBE_PREFIX}*`];
export const HEALTH_PREFIXES = ['HEALTH#*', 'HEALTHSTATE#*', 'GAPS#*', 'REMEDY#*@*'];
export const MONITOR_COST_PREFIX = 'MONITORCOST#';

export function monitorJobName(config: StageConfig): string {
  return `ceap-${config.stage}-monitor`;
}

export function finderJobName(config: StageConfig, name: string): string {
  return `ceap-${config.stage}-${name}`;
}

export function recipeJobName(config: StageConfig): string {
  return `ceap-${config.stage}-${RECIPE_JOB}`;
}

export function cubeJobName(config: StageConfig): string {
  return `ceap-${config.stage}-cube`;
}

export function checksJobName(config: StageConfig): string {
  return `ceap-${config.stage}-checks`;
}

export const FINDING_PREFIX = 'FINDING#';
export const ONLINE_PREFIXES = ['FEATURES#*', 'AGREEMENT#*', 'DRIFT#*'];

export function busName(config: StageConfig): string {
  return `ceap-${config.stage}`;
}

export function buildRunStatements(config: StageConfig): iam.PolicyStatement[] {
  const arn = (service: string, resource: string) => `arn:aws:${service}:${config.region}:${config.account}:${resource}`;
  return [
    new iam.PolicyStatement({ actions: ['dynamodb:GetItem', 'dynamodb:Query'], resources: [arn('dynamodb', `table/${stateTableName(config)}`)] }),
    new iam.PolicyStatement({
      actions: ['dynamodb:PutItem', 'dynamodb:DeleteItem', 'dynamodb:BatchWriteItem'],
      resources: [arn('dynamodb', `table/${stateTableName(config)}`)],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': [`${FINDING_PREFIX}*`, TAXI_DATASET_KEY, ...ONLINE_PREFIXES, ...HOME_PREFIXES, ...HEALTH_PREFIXES] } },
    }),
    new iam.PolicyStatement({
      actions: ['dynamodb:UpdateItem'],
      resources: [arn('dynamodb', `table/${stateTableName(config)}`)],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': [`${MONITOR_COST_PREFIX}*`] } },
    }),
    new iam.PolicyStatement({
      actions: ['dynamodb:PutItem'],
      resources: [arn('dynamodb', `table/${stateTableName(config)}`)],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': [`AUDIT#${config.stage}`, 'AUDITIDX#*'] } },
    }),
    new iam.PolicyStatement({ actions: ['events:PutEvents'], resources: [arn('events', `event-bus/${busName(config)}`)] }),
  ];
}
