import * as path from 'path';
import { Validations } from 'aws-cdk-lib';
import * as glue from 'aws-cdk-lib/aws-glue';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as assets from 'aws-cdk-lib/aws-s3-assets';
import { Construct } from 'constructs';
import { FINDING_PREFIX, GLUE_TIMEOUT_MINUTES, GLUE_VERSION, GLUE_WORKERS, JOBS_DIR, TABLE_CATALOG, stateTableName } from './ingest-jobs';
import { StageConfig } from './stage-config';

export const ANOMALY_MODULES = 'scikit-learn==1.5.2';

export interface AnomalyJobProps {
  config: StageConfig;
  key: kms.IKey;
  tableBucketArn: string;
  tableBucketName: string;
  securityConfiguration: string;
}

export function anomalyJobName(config: StageConfig): string {
  return `ceap-${config.stage}-anomaly`;
}

export class AnomalyJob extends Construct {
  readonly role: iam.Role;
  readonly jobName: string;

  constructor(scope: Construct, id: string, props: AnomalyJobProps) {
    super(scope, id);
    const { config } = props;
    this.role = new iam.Role(this, 'Role', {
      roleName: `ceap-${config.stage}-anomaly-${config.region}`,
      assumedBy: new iam.ServicePrincipal('glue.amazonaws.com'),
    });
    for (const statement of buildAnomalyStatements(props)) {
      this.role.addToPolicy(statement);
    }
    Validations.of(this.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'Wildcards are limited to the stage table bucket tables (read only), the Glue log groups, FINDING# keys of the state table and the asset objects CDK grants.',
    });
    this.jobName = this.createJob(props).ref;
  }

  private createJob(props: AnomalyJobProps): glue.CfnJob {
    const { config } = props;
    const library = new assets.Asset(this, 'Library', { path: path.join(JOBS_DIR, 'src'), exclude: ['**/__pycache__', '**/*.pyc'] });
    const script = new assets.Asset(this, 'Script', { path: path.join(JOBS_DIR, 'glue', 'anomaly.py') });
    library.grantRead(this.role);
    script.grantRead(this.role);
    return new glue.CfnJob(this, 'Job', {
      name: anomalyJobName(config),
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
        '--extra-py-files': library.s3ObjectUrl,
        '--additional-python-modules': ANOMALY_MODULES,
        '--catalog': TABLE_CATALOG,
        '--catalog_id': `${config.account}:${TABLE_CATALOG}/${props.tableBucketName}`,
        '--state_table': stateTableName(config),
        '--row_cap': String(config.anomalyRowCap),
        '--enable-metrics': 'true',
        '--enable-continuous-cloudwatch-log': 'true',
      },
    });
  }
}

export function buildAnomalyStatements(props: AnomalyJobProps): iam.PolicyStatement[] {
  const { config } = props;
  const arn = (service: string, resource: string) => `arn:aws:${service}:${config.region}:${config.account}:${resource}`;
  const catalog = `${TABLE_CATALOG}/${props.tableBucketName}`;
  const table = arn('dynamodb', `table/${stateTableName(config)}`);
  return [
    new iam.PolicyStatement({
      actions: ['s3tables:GetTableBucket', 's3tables:GetNamespace', 's3tables:GetTable', 's3tables:GetTableMetadataLocation', 's3tables:GetTableData'],
      resources: [props.tableBucketArn, `${props.tableBucketArn}/table/*`],
    }),
    new iam.PolicyStatement({
      actions: ['glue:GetCatalog', 'glue:GetDatabase', 'glue:GetTable', 'glue:GetTables'],
      resources: [arn('glue', 'catalog'), arn('glue', `catalog/${TABLE_CATALOG}`), arn('glue', `catalog/${catalog}`), arn('glue', `database/${catalog}/*`), arn('glue', `table/${catalog}/*`)],
    }),
    new iam.PolicyStatement({ actions: ['lakeformation:GetDataAccess'], resources: ['*'] }),
    new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:GenerateDataKey', 'kms:Encrypt'], resources: [props.key.keyArn] }),
    new iam.PolicyStatement({
      actions: ['logs:CreateLogGroup', 'logs:CreateLogStream', 'logs:PutLogEvents', 'logs:AssociateKmsKey'],
      resources: [arn('logs', 'log-group:/aws-glue/*')],
    }),
    new iam.PolicyStatement({ actions: ['cloudwatch:PutMetricData'], resources: ['*'], conditions: { StringEquals: { 'cloudwatch:namespace': 'Glue' } } }),
    new iam.PolicyStatement({ actions: ['dynamodb:GetItem', 'dynamodb:Query'], resources: [table] }),
    new iam.PolicyStatement({
      actions: ['dynamodb:PutItem'],
      resources: [table],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': [`${FINDING_PREFIX}*`] } },
    }),
  ];
}
