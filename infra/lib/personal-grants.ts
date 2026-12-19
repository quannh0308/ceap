import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as s3tables from 'aws-cdk-lib/aws-s3tables';
import * as secretsmanager from 'aws-cdk-lib/aws-secretsmanager';
import { Construct } from 'constructs';
import { TABLE_CATALOG } from './ingest-jobs';
import { StageConfig } from './stage-config';

export const PERSONAL_NAMESPACE = 'ceap';
export const PERSONAL_KEY_LENGTH = 64;

export function personalBucketName(config: StageConfig): string {
  return `ceap-${config.stage}-personal`;
}

export function personalKeyName(config: StageConfig): string {
  return `ceap/${config.stage}/personal-key`;
}

export function personalCatalogId(config: StageConfig): string {
  return `${config.account}:${TABLE_CATALOG}/${personalBucketName(config)}`;
}

export interface PersonalStoreProps {
  config: StageConfig;
  removalPolicy: RemovalPolicy;
  dataKey: kms.IKey;
}

export class PersonalStore extends Construct {
  readonly bucketArn: string;
  readonly key: kms.Key;
  readonly secret: secretsmanager.Secret;

  constructor(scope: Construct, id: string, props: PersonalStoreProps) {
    super(scope, id);
    const { config } = props;
    this.key = new kms.Key(this, 'DataKey', {
      alias: `ceap-${config.stage}-personal`,
      description: `ceap-${config.stage} personal hash key`,
      enableKeyRotation: true,
      removalPolicy: props.removalPolicy,
    });
    const bucket = new s3tables.CfnTableBucket(this, 'Bucket', {
      tableBucketName: personalBucketName(config),
      encryptionConfiguration: { sseAlgorithm: 'aws:kms', kmsKeyArn: props.dataKey.keyArn },
    });
    bucket.applyRemovalPolicy(props.removalPolicy);
    new s3tables.CfnNamespace(this, 'Namespace', { namespace: PERSONAL_NAMESPACE, tableBucketArn: bucket.attrTableBucketArn });
    this.bucketArn = bucket.attrTableBucketArn;
    this.secret = new secretsmanager.Secret(this, 'Key', {
      secretName: personalKeyName(config),
      description: 'HMAC key for hashed personal columns. Rotating it needs a re-ingest of every dataset.',
      encryptionKey: this.key,
      generateSecretString: { passwordLength: PERSONAL_KEY_LENGTH, excludePunctuation: true },
      removalPolicy: props.removalPolicy,
    });
    Validations.of(this.secret).acknowledge({
      id: 'AwsSolutions-SMG4',
      reason: 'Every hashed personal column depends on this key, so a rotation needs a re-ingest of every dataset and runs by hand.',
    });
  }
}

export function buildPersonalStatements(config: StageConfig, store: PersonalStore): iam.PolicyStatement[] {
  const { bucketArn } = store;
  const arn = (resource: string) => `arn:aws:glue:${config.region}:${config.account}:${resource}`;
  const catalog = `${TABLE_CATALOG}/${personalBucketName(config)}`;
  return [
    new iam.PolicyStatement({ actions: ['s3tables:*'], resources: [bucketArn, `${bucketArn}/table/*`] }),
    new iam.PolicyStatement({
      actions: ['glue:GetCatalog', 'glue:GetDatabase', 'glue:GetTable', 'glue:GetTables', 'glue:CreateTable', 'glue:UpdateTable'],
      resources: [arn(`catalog/${catalog}`), arn(`database/${catalog}/*`), arn(`table/${catalog}/*`)],
    }),
    new iam.PolicyStatement({ actions: ['secretsmanager:GetSecretValue'], resources: [store.secret.secretArn] }),
    new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:Encrypt', 'kms:GenerateDataKey'], resources: [store.key.keyArn] }),
  ];
}

export function personalCatalog(config: StageConfig): string {
  return `${TABLE_CATALOG}/${personalBucketName(config)}`;
}

export const PERSONAL_READ_TAG = 'dataset';
export const PERSONAL_READ_ACTIONS = ['s3tables:GetTable', 's3tables:GetTableMetadataLocation', 's3tables:GetTableData'];

export function personalReadRoleName(config: StageConfig): string {
  return `ceap-${config.stage}-personal-read`;
}

export function personalReadRoleArn(config: StageConfig): string {
  return `arn:aws:iam::${config.account}:role/${personalReadRoleName(config)}`;
}

export const PERSONAL_DERIVED_SUFFIXES = ['__profiles', '__find_segments', '__find_anomalies'];

export const PERSONAL_RESULTS_PREFIX = 'athena-personal/';

export function personalWorkgroupName(config: StageConfig): string {
  return `ceap-${config.stage}-personal`;
}

export function personalRunSecretPrefix(config: StageConfig): string {
  return `ceap/${config.stage}/personal-run/`;
}

export function buildAssumePersonalReadStatement(config: StageConfig): iam.PolicyStatement {
  return new iam.PolicyStatement({ actions: ['sts:AssumeRole', 'sts:TagSession'], resources: [personalReadRoleArn(config)] });
}

export function buildTaggedPersonalReadStatements(config: StageConfig, dataKeyArn: string): iam.PolicyStatement[] {
  const bucketArn = `arn:aws:s3tables:${config.region}:${config.account}:bucket/${personalBucketName(config)}`;
  const arn = (resource: string) => `arn:aws:glue:${config.region}:${config.account}:${resource}`;
  const catalog = personalCatalog(config);
  const table = `ds_\${aws:PrincipalTag/${PERSONAL_READ_TAG}}`;
  const tables = [table, ...PERSONAL_DERIVED_SUFFIXES.map((s) => table + s)];
  return [
    new iam.PolicyStatement({
      actions: PERSONAL_READ_ACTIONS,
      resources: [`${bucketArn}/table/*`],
      conditions: { StringEquals: { 's3tables:namespace': PERSONAL_NAMESPACE, 's3tables:tableName': tables } },
    }),
    new iam.PolicyStatement({ actions: ['s3tables:GetTableBucket', 's3tables:GetNamespace'], resources: [bucketArn] }),
    new iam.PolicyStatement({
      actions: ['glue:GetCatalog', 'glue:GetDatabase', 'glue:GetTable'],
      resources: [
        arn('catalog'),
        arn(`catalog/${TABLE_CATALOG}`),
        arn(`catalog/${catalog}`),
        arn(`database/${catalog}/${PERSONAL_NAMESPACE}`),
        ...tables.map((t) => arn(`table/${catalog}/${PERSONAL_NAMESPACE}/${t}`)),
      ],
    }),
    new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:Encrypt', 'kms:GenerateDataKey'], resources: [dataKeyArn] }),
  ];
}

export function buildTaggedPersonalQueryStatements(config: StageConfig, artifactsBucketArn: string): iam.PolicyStatement[] {
  const arn = (service: string, resource: string) => `arn:aws:${service}:${config.region}:${config.account}:${resource}`;
  return [
    new iam.PolicyStatement({
      actions: ['athena:StartQueryExecution', 'athena:GetQueryExecution', 'athena:GetQueryResults'],
      resources: [arn('athena', `workgroup/${personalWorkgroupName(config)}`)],
    }),
    new iam.PolicyStatement({
      actions: ['s3:GetObject', 's3:PutObject'],
      resources: [`${artifactsBucketArn}/${PERSONAL_RESULTS_PREFIX}\${aws:PrincipalTag/${PERSONAL_READ_TAG}}/*`],
    }),
    new iam.PolicyStatement({ actions: ['s3:GetBucketLocation'], resources: [artifactsBucketArn] }),
    new iam.PolicyStatement({ actions: ['lakeformation:GetDataAccess'], resources: ['*'] }),
  ];
}

export interface PersonalReadRoleProps {
  config: StageConfig;
  dataKey: kms.IKey;
  artifactsBucketArn: string;
  trusted: string[];
}

export class PersonalReadRole extends Construct {
  readonly role: iam.Role;

  constructor(scope: Construct, id: string, props: PersonalReadRoleProps) {
    super(scope, id);
    const { config } = props;
    const conditions = {
      Null: { [`aws:RequestTag/${PERSONAL_READ_TAG}`]: 'false' },
      'ForAllValues:StringEquals': { 'aws:TagKeys': [PERSONAL_READ_TAG] },
    };
    const principals = props.trusted.map((arn) => new iam.ArnPrincipal(arn));
    this.role = new iam.Role(this, 'Role', {
      roleName: personalReadRoleName(config),
      description: 'Reads one personal table, the one named by the session tag dataset that trusted code sets.',
      assumedBy: new iam.PrincipalWithConditions(new iam.SessionTagsPrincipal(new iam.CompositePrincipal(...principals)), conditions),
      maxSessionDuration: Duration.hours(1),
    });
    [...buildTaggedPersonalReadStatements(config, props.dataKey.keyArn), ...buildTaggedPersonalQueryStatements(config, props.artifactsBucketArn)].forEach((st) =>
      this.role.addToPolicy(st),
    );
    Validations.of(this.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason:
        'The table wildcard is narrowed by the s3tables:tableName condition to ds_<the session tag dataset>; the result objects sit under athena-personal/<the session tag dataset>/; lakeformation:GetDataAccess has no resource form.',
    });
  }
}

export function buildPersonalProbeStatements(config: StageConfig): iam.PolicyStatement[] {
  const arn = (resource: string) => `arn:aws:glue:${config.region}:${config.account}:${resource}`;
  const catalog = personalCatalog(config);
  return [
    new iam.PolicyStatement({
      actions: ['glue:GetCatalog', 'glue:GetDatabase', 'glue:GetTable'],
      resources: [arn(`catalog/${catalog}`), arn(`database/${catalog}/*`), arn(`table/${catalog}/*`)],
    }),
    buildAssumePersonalReadStatement(config),
    new iam.PolicyStatement({
      actions: ['secretsmanager:CreateSecret', 'secretsmanager:GetSecretValue', 'secretsmanager:DeleteSecret'],
      resources: [`arn:aws:secretsmanager:${config.region}:${config.account}:secret:${personalRunSecretPrefix(config)}*`],
    }),
    new iam.PolicyStatement({ actions: ['secretsmanager:ListSecrets'], resources: ['*'] }),
  ];
}
