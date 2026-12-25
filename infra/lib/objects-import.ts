import * as path from 'path';
import { Validations } from 'aws-cdk-lib';
import * as glue from 'aws-cdk-lib/aws-glue';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as s3tables from 'aws-cdk-lib/aws-s3tables';
import * as assets from 'aws-cdk-lib/aws-s3-assets';
import { Construct } from 'constructs';
import {
  GLUE_TIMEOUT_MINUTES, GLUE_VERSION, GLUE_WORKERS, IMPORTS_PREFIX, JOBS_DIR, OBJECT_MODULES, SUMMARY_PREFIX, TABLE_CATALOG, UPLOADS_PREFIX,
  buildCatalogStatements,
} from './ingest-jobs';
import { JOB_DATABASE_PERMISSIONS, JOB_TABLE_PERMISSIONS, grantDatabase, grantTables } from './lake-grants';
import { StageConfig } from './stage-config';

/** The decoders the object load runs: Pillow for images, PyAV (FFmpeg) for clips. */
export const OBJECT_DECODERS = 'pillow==11.3.0,av==12.3.0';

export interface ObjectsImportProps {
  config: StageConfig;
  key: kms.IKey;
  landing: s3.IBucket;
  artifacts: s3.IBucket;
  tableBucketArn: string;
  tableBucketName: string;
  library: assets.Asset;
  securityConfiguration: string;
  namespace: s3tables.CfnNamespace;
}

export function objectsJobName(config: StageConfig): string {
  return `ceap-${config.stage}-objects`;
}

export function objectsRoleName(config: StageConfig): string {
  return `ceap-${config.stage}-glue-objects-${config.region}`;
}

/** buildObjectReadStatements read objects in place, from the same sources the import copier may read; nothing is copied. */
export function buildObjectReadStatements(config: StageConfig): iam.PolicyStatement[] {
  const read = ['s3:GetObject', 's3:ListBucket'];
  const out: iam.PolicyStatement[] = [];
  if (config.sourceAccounts.length > 0) {
    out.push(new iam.PolicyStatement({ actions: read, resources: ['*'], conditions: { StringEquals: { 'aws:ResourceAccount': config.sourceAccounts } } }));
    out.push(new iam.PolicyStatement({
      actions: ['kms:Decrypt'],
      resources: config.sourceAccounts.map((a) => `arn:aws:kms:*:${a}:key/*`),
      conditions: { StringLike: { 'kms:ViaService': 's3.*.amazonaws.com' } },
    }));
  }
  if (config.openBuckets.length > 0) {
    out.push(new iam.PolicyStatement({ actions: read, resources: config.openBuckets.flatMap((b) => [`arn:aws:s3:::${b.bucket}`, `arn:aws:s3:::${b.bucket}/*`]) }));
  }
  return out;
}

/** ObjectsImport is the object set load: a manifest, segment rows or a listing, a probe of each object in place, one Iceberg table and its data version. */
export class ObjectsImport extends Construct {
  readonly role: iam.Role;
  readonly jobName: string;

  constructor(scope: Construct, id: string, props: ObjectsImportProps) {
    super(scope, id);
    this.role = this.createRole(props);
    const script = new assets.Asset(this, 'Script', { path: path.join(JOBS_DIR, 'glue', 'objects.py') });
    script.grantRead(this.role);
    props.library.grantRead(this.role);
    this.jobName = objectsJobName(props.config);
    new glue.CfnJob(this, 'Job', {
      name: this.jobName,
      role: this.role.roleArn,
      glueVersion: GLUE_VERSION,
      command: { name: 'glueetl', pythonVersion: '3', scriptLocation: script.s3ObjectUrl },
      workerType: 'G.1X',
      numberOfWorkers: GLUE_WORKERS,
      timeout: GLUE_TIMEOUT_MINUTES,
      maxRetries: 0,
      executionProperty: { maxConcurrentRuns: 10 },
      securityConfiguration: props.securityConfiguration,
      defaultArguments: {
        '--datalake-formats': 'iceberg',
        '--extra-py-files': props.library.s3ObjectUrl,
        '--additional-python-modules': OBJECT_MODULES,
        '--catalog': TABLE_CATALOG,
        '--catalog_id': `${props.config.account}:${TABLE_CATALOG}/${props.tableBucketName}`,
        '--warehouse': props.artifacts.s3UrlForObject('warehouse/'),
        '--additional-python-modules': OBJECT_DECODERS,
        '--enable-metrics': 'true',
        '--enable-continuous-cloudwatch-log': 'true',
      },
    });
  }

  private createRole(props: ObjectsImportProps): iam.Role {
    const { config, artifacts, landing } = props;
    const role = new iam.Role(this, 'Role', { roleName: objectsRoleName(config), assumedBy: new iam.ServicePrincipal('glue.amazonaws.com') });
    const statements = [
      ...buildObjectReadStatements(config),
      ...buildCatalogStatements({ ...props, personal: { statements: [], args: {}, probeStatements: [], probeArgs: {} } }),
      new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [landing.arnForObjects(`${UPLOADS_PREFIX}*`), landing.arnForObjects(`${IMPORTS_PREFIX}*`)] }),
      new iam.PolicyStatement({ actions: ['s3:PutObject'], resources: [artifacts.arnForObjects(`${SUMMARY_PREFIX}*`)] }),
      new iam.PolicyStatement({ actions: ['s3:GetObject', 's3:PutObject', 's3:DeleteObject'], resources: [artifacts.arnForObjects('warehouse/*')] }),
      new iam.PolicyStatement({ actions: ['s3tables:*'], resources: [props.tableBucketArn, `${props.tableBucketArn}/table/*`] }),
      new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:GenerateDataKey', 'kms:Encrypt'], resources: [props.key.keyArn] }),
    ];
    statements.forEach((s) => role.addToPolicy(s));
    Validations.of(role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'Wildcards are the owner object sources the copier may also read, the uploads/, imports/, ingest/ and warehouse/ prefixes, the stage table bucket tables and the Glue log groups.',
    });
    const grant = { config, tableBucketName: props.tableBucketName, database: props.namespace.namespace, roleArn: role.roleArn };
    grantDatabase(this, 'DatabaseGrant', { ...grant, permissions: JOB_DATABASE_PERMISSIONS }).addResourceDependency(props.namespace);
    grantTables(this, 'TablesGrant', { ...grant, permissions: JOB_TABLE_PERMISSIONS }).addResourceDependency(props.namespace);
    return role;
  }
}
