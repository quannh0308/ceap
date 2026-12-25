import { CfnOutput, Stack, StackProps } from 'aws-cdk-lib';
import * as athena from 'aws-cdk-lib/aws-athena';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as s3tables from 'aws-cdk-lib/aws-s3tables';
import { Construct } from 'constructs';
import { AnomalyJob } from './anomaly-job';
import { BlockApp, buildRecipeJobAppStatements } from './block-app';
import { pickRemovalPolicy } from './foundation-stack';
import { IngestJobs, PersonalAccess, TABLE_CATALOG, brainJobName } from './ingest-jobs';
import { JOB_DATABASE_PERMISSIONS, JOB_TABLE_PERMISSIONS, READER_TABLE_PERMISSIONS, grantDatabase, grantTables } from './lake-grants';
import { LakeTables } from './lake-tables';
import { ObjectsImport } from './objects-import';
import { OutcomeSchedules } from './outcome-schedules';
import { PersonalStore, buildPersonalProbeStatements, buildPersonalStatements, personalBucketName, personalCatalogId, personalKeyName, personalReadRoleArn, personalRunSecretPrefix, personalWorkgroupName } from './personal-grants';
import { SLOT_NAMESPACE, SlotRole, buildSlotJobStatements, slotBucketArn, slotBucketName } from './slot-role';
import { SlotStates } from './slot-states';
import { StageConfig } from './stage-config';

export const NAMESPACE = 'ceap';
export const SCAN_LIMIT_BYTES = 1024 * 1024 * 1024;
export const HEAVY_RESULTS_PREFIX = 'athena-heavy/';

export function heavyWorkgroupName(config: StageConfig): string {
  return `ceap-${config.stage}-heavy`;
}

export interface DataStackProps extends StackProps {
  config: StageConfig;
  key: kms.IKey;
  landing: s3.IBucket;
  artifacts: s3.IBucket;
}

function buildPersonalAccess(config: StageConfig, personal: PersonalStore, key: kms.IKey, artifacts: s3.IBucket): PersonalAccess {
  return {
    statements: buildPersonalStatements(config, personal),
    args: { '--personal_catalog_id': personalCatalogId(config), '--personal_key_name': personalKeyName(config) },
    probeStatements: buildPersonalProbeStatements(config),
    probeArgs: {
      '--personal_catalog_id': personalCatalogId(config),
      '--personal_bucket_arn': `arn:aws:s3tables:${config.region}:${config.account}:bucket/${personalBucketName(config)}`,
      '--read_role_arn': personalReadRoleArn(config),
      '--run_secret_prefix': personalRunSecretPrefix(config),
      '--region': config.region,
      '--personal_workgroup': personalWorkgroupName(config),
      '--results_bucket': artifacts.bucketName,
      '--kms_key': key.keyArn,
    },
  };
}

export class DataStack extends Stack {
  readonly tableBucketArn: string;
  readonly workgroup: string;
  readonly tableCatalog: string;
  readonly jobs: IngestJobs;
  readonly anomaly: AnomalyJob;
  readonly lake: LakeTables;

  constructor(scope: Construct, id: string, props: DataStackProps) {
    super(scope, id, props);
    const { config, key, artifacts } = props;
    const tableBucketName = `ceap-${config.stage}-tables`;
    const tableBucket = new s3tables.CfnTableBucket(this, 'TableBucket', {
      tableBucketName,
      encryptionConfiguration: { sseAlgorithm: 'aws:kms', kmsKeyArn: key.keyArn },
    });
    tableBucket.applyRemovalPolicy(pickRemovalPolicy(config));
    const namespace = new s3tables.CfnNamespace(this, 'Namespace', {
      namespace: NAMESPACE,
      tableBucketArn: tableBucket.attrTableBucketArn,
    });
    const workgroup = this.createWorkgroup(config, key, artifacts);
    this.createPersonalWorkgroup(config, key);
    this.createHeavyWorkgroup(config, key, artifacts);
    const personal = new PersonalStore(this, 'Personal', { config, removalPolicy: pickRemovalPolicy(config), dataKey: key });
    this.tableBucketArn = tableBucket.attrTableBucketArn;
    this.workgroup = workgroup.name;
    this.tableCatalog = `${TABLE_CATALOG}/${tableBucketName}`;
    this.jobs = new IngestJobs(this, 'IngestJobs', {
      config,
      key,
      landing: props.landing,
      artifacts,
      tableBucketArn: this.tableBucketArn,
      tableBucketName,
      personal: buildPersonalAccess(config, personal, key, artifacts),
    });
    this.anomaly = new AnomalyJob(this, 'AnomalyJob', { config, key, tableBucketArn: this.tableBucketArn, tableBucketName, securityConfiguration: this.jobs.securityConfiguration });
    this.grantJobs(config, tableBucketName, namespace);
    this.createSlots(props, tableBucketName);
    this.lake = new LakeTables(this, 'Lake', { config, key, artifacts, tableBucketArn: this.tableBucketArn, tableBucketName, namespace });
    new OutcomeSchedules(this, 'OutcomeSchedules', { config, jobNames: [this.jobs.replayJobName, this.jobs.outcomesJobName] });
    new ObjectsImport(this, 'ObjectsImport', { config, key, landing: props.landing, artifacts, tableBucketArn: this.tableBucketArn, tableBucketName,
      library: this.jobs.library, securityConfiguration: this.jobs.securityConfiguration, namespace });
    new CfnOutput(this, 'TableBucketArn', { key: 'TableBucketArn', value: this.tableBucketArn });
    new CfnOutput(this, 'AthenaWorkgroup', { key: 'AthenaWorkgroup', value: this.workgroup });
  }

  // createSlots is the slot namespace, the locked-down slot role and job, and the slot workflow.
  private createSlots(props: DataStackProps, tableBucketName: string): void {
    const { config, key, artifacts } = props;
    const slotProps = {
      config, key, landing: props.landing, artifacts, tableBucketArn: this.tableBucketArn, tableBucketName,
      library: this.jobs.library, securityConfiguration: this.jobs.securityConfiguration,
    };
    const slot = new SlotRole(this, 'Slot', slotProps);
    new BlockApp(this, 'BlockApp', { slotProps, slot });
    buildRecipeJobAppStatements(config, artifacts).forEach((st) => this.jobs.role.addToPolicy(st));
    for (const s of buildSlotJobStatements(config)) {
      this.jobs.role.addToPolicy(s);
    }
    for (const [id, roleArn] of [['SlotRole', slot.role.roleArn], ['SlotJobs', this.jobs.role.roleArn]] as const) {
      const grant = { config, tableBucketName: slotBucketName(config), database: SLOT_NAMESPACE, roleArn };
      const db = grantDatabase(this, `${id}DatabaseGrant`, { ...grant, permissions: JOB_DATABASE_PERMISSIONS });
      db.addResourceDependency(slot.namespace);
      grantTables(this, `${id}TablesGrant`, { ...grant, permissions: JOB_TABLE_PERMISSIONS }).addResourceDependency(db);
    }
    new SlotStates(this, 'SlotStates', {
      config, key, brainJobName: brainJobName(config), slotJobName: slot.jobName, tableBucketArn: slotBucketArn(config),
      apps: slot.apps, appCode: slot.appCode, landingBucket: props.landing.bucketName, artifactsBucket: artifacts.bucketName, lakeBucketArn: this.tableBucketArn,
    });
  }

  /** The slot subnet names its own zone, so synth needs no zone lookup in the stage account. */
  override get availabilityZones(): string[] {
    return [`${this.region}a`, `${this.region}b`];
  }

  private grantJobs(config: StageConfig, tableBucketName: string, namespace: s3tables.CfnNamespace): void {
    const jobGrant = { config, tableBucketName, database: NAMESPACE, roleArn: this.jobs.role.roleArn };
    grantDatabase(this, 'JobDatabaseGrant', { ...jobGrant, permissions: JOB_DATABASE_PERMISSIONS }).addResourceDependency(namespace);
    grantTables(this, 'JobTablesGrant', { ...jobGrant, permissions: JOB_TABLE_PERMISSIONS }).addResourceDependency(namespace);
    const ingestGrant = { ...jobGrant, roleArn: this.jobs.ingestRole.roleArn };
    const ingestDatabase = grantDatabase(this, 'IngestDatabaseGrant', { ...ingestGrant, permissions: JOB_DATABASE_PERMISSIONS });
    ingestDatabase.addResourceDependency(namespace);
    grantTables(this, 'IngestTablesGrant', { ...ingestGrant, permissions: JOB_TABLE_PERMISSIONS }).addResourceDependency(ingestDatabase);
    const probeGrant = { ...jobGrant, roleArn: this.jobs.probeRole.roleArn };
    grantDatabase(this, 'ProbeDatabaseGrant', { ...probeGrant, permissions: ['DESCRIBE'] }).addResourceDependency(namespace);
    grantTables(this, 'ProbeTablesGrant', { ...probeGrant, permissions: READER_TABLE_PERMISSIONS }).addResourceDependency(namespace);
    const anomalyGrant = { config, tableBucketName, database: NAMESPACE, roleArn: this.anomaly.role.roleArn };
    grantDatabase(this, 'AnomalyDatabaseGrant', { ...anomalyGrant, permissions: ['DESCRIBE'] }).addResourceDependency(namespace);
    grantTables(this, 'AnomalyTablesGrant', { ...anomalyGrant, permissions: READER_TABLE_PERMISSIONS }).addResourceDependency(namespace);
  }

  private createPersonalWorkgroup(config: StageConfig, key: kms.IKey): athena.CfnWorkGroup {
    return new athena.CfnWorkGroup(this, 'PersonalWorkgroup', {
      name: personalWorkgroupName(config),
      description: 'Reads one personal table per query with a session tagged by dataset; each query sets its own result place under athena-personal/<dataset>/.',
      state: 'ENABLED',
      recursiveDeleteOption: config.removal === 'destroy',
      workGroupConfiguration: {
        bytesScannedCutoffPerQuery: SCAN_LIMIT_BYTES,
        enforceWorkGroupConfiguration: false,
        publishCloudWatchMetricsEnabled: true,
        resultConfiguration: { encryptionConfiguration: { encryptionOption: 'SSE_KMS', kmsKey: key.keyArn } },
      },
    });
  }

  // The heavy workgroup takes the large queries the gate let through; its cutoff is a backstop, the gate is the brake.
  private createHeavyWorkgroup(config: StageConfig, key: kms.IKey, artifacts: s3.IBucket): athena.CfnWorkGroup {
    return new athena.CfnWorkGroup(this, 'HeavyWorkgroup', {
      name: heavyWorkgroupName(config),
      description: 'Large queries the budget gate let through; only the heavy query runner may start them.',
      state: 'ENABLED',
      recursiveDeleteOption: config.removal === 'destroy',
      workGroupConfiguration: {
        bytesScannedCutoffPerQuery: config.athena.heavyCutoffBytes,
        enforceWorkGroupConfiguration: true,
        publishCloudWatchMetricsEnabled: true,
        resultConfiguration: {
          outputLocation: `s3://${artifacts.bucketName}/${HEAVY_RESULTS_PREFIX}`,
          encryptionConfiguration: { encryptionOption: 'SSE_KMS', kmsKey: key.keyArn },
        },
      },
    });
  }

  private createWorkgroup(config: StageConfig, key: kms.IKey, artifacts: s3.IBucket): athena.CfnWorkGroup {
    return new athena.CfnWorkGroup(this, 'Workgroup', {
      name: `ceap-${config.stage}`,
      state: 'ENABLED',
      recursiveDeleteOption: config.removal === 'destroy',
      workGroupConfiguration: {
        bytesScannedCutoffPerQuery: SCAN_LIMIT_BYTES,
        enforceWorkGroupConfiguration: true,
        publishCloudWatchMetricsEnabled: true,
        resultConfiguration: {
          outputLocation: `s3://${artifacts.bucketName}/athena/`,
          encryptionConfiguration: { encryptionOption: 'SSE_KMS', kmsKey: key.keyArn },
        },
      },
    });
  }
}
