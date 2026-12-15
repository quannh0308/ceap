import { RemovalPolicy, Validations } from 'aws-cdk-lib';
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
      description: `ceap-${config.stage} personal data key`,
      enableKeyRotation: true,
      removalPolicy: props.removalPolicy,
    });
    this.key.addToResourcePolicy(
      new iam.PolicyStatement({
        sid: 'AllowS3TablesMaintenance',
        principals: [new iam.ServicePrincipal('maintenance.s3tables.amazonaws.com')],
        actions: ['kms:GenerateDataKey', 'kms:Decrypt'],
        resources: ['*'],
        conditions: { StringLike: { 'kms:EncryptionContext:aws:s3:arn': `arn:aws:s3tables:${config.region}:${config.account}:bucket/${personalBucketName(config)}/*` } },
      }),
    );
    const bucket = new s3tables.CfnTableBucket(this, 'Bucket', {
      tableBucketName: personalBucketName(config),
      encryptionConfiguration: { sseAlgorithm: 'aws:kms', kmsKeyArn: this.key.keyArn },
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

export function buildPersonalReadStatements(config: StageConfig): iam.PolicyStatement[] {
  const bucketArn = `arn:aws:s3tables:${config.region}:${config.account}:bucket/${personalBucketName(config)}`;
  const arn = (resource: string) => `arn:aws:glue:${config.region}:${config.account}:${resource}`;
  const catalog = personalCatalog(config);
  return [
    new iam.PolicyStatement({ actions: ['s3tables:GetTable', 's3tables:GetTableMetadataLocation', 's3tables:GetTableData'], resources: [`${bucketArn}/table/*`] }),
    new iam.PolicyStatement({ actions: ['s3tables:GetTableBucket', 's3tables:GetNamespace'], resources: [bucketArn] }),
    new iam.PolicyStatement({
      actions: ['glue:GetCatalog', 'glue:GetDatabase', 'glue:GetTable'],
      resources: [arn(`catalog/${catalog}`), arn(`database/${catalog}/*`), arn(`table/${catalog}/*`)],
    }),
    new iam.PolicyStatement({
      actions: ['kms:Decrypt'],
      resources: ['*'],
      conditions: { 'ForAnyValue:StringEquals': { 'kms:ResourceAliases': `alias/${personalBucketName(config)}` } },
    }),
  ];
}
