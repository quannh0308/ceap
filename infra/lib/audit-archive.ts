import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { DynamoEventSource, SqsDlq } from 'aws-cdk-lib/aws-lambda-event-sources';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export const AUDIT_RETENTION_DAYS = 400;
export const AUDIT_PREFIX = 'AUDIT#';
export const AUDIT_INDEX_PREFIX = 'AUDITIDX#';

export interface AuditArchiveProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  handler: lambda.Function;
}

export function auditBucketName(config: StageConfig): string {
  return `ceap-${config.stage}-audit-${config.account}`;
}

export function buildAuditDenyStatement(table: dynamodb.ITableV2): iam.PolicyStatement {
  return new iam.PolicyStatement({
    effect: iam.Effect.DENY,
    actions: ['dynamodb:UpdateItem', 'dynamodb:DeleteItem'],
    resources: [table.tableArn],
    conditions: { 'ForAnyValue:StringLike': { 'dynamodb:LeadingKeys': [`${AUDIT_PREFIX}*`, `${AUDIT_INDEX_PREFIX}*`] } },
  });
}

export class AuditArchive extends Construct {
  readonly bucket: s3.Bucket;

  constructor(scope: Construct, id: string, props: AuditArchiveProps) {
    super(scope, id);
    this.bucket = new s3.Bucket(this, 'Bucket', {
      bucketName: auditBucketName(props.config),
      encryption: s3.BucketEncryption.KMS,
      encryptionKey: props.key,
      bucketKeyEnabled: true,
      blockPublicAccess: s3.BlockPublicAccess.BLOCK_ALL,
      enforceSSL: true,
      versioned: true,
      objectLockEnabled: true,
      objectLockDefaultRetention: s3.ObjectLockRetention.governance(Duration.days(AUDIT_RETENTION_DAYS)),
      removalPolicy: RemovalPolicy.RETAIN,
    });
    Validations.of(this.bucket).acknowledge({ id: 'AwsSolutions-S1', reason: 'Object Lock keeps every version of each audit copy; server access logs would need a second bucket.' });
    this.bucket.grantPut(props.handler);
    props.handler.addEnvironment('CEAP_AUDIT_BUCKET', this.bucket.bucketName);
    props.handler.addToRolePolicy(buildAuditDenyStatement(props.table));
    const dlq = new sqs.Queue(this, 'Failed', { encryption: sqs.QueueEncryption.KMS, encryptionMasterKey: props.key, enforceSSL: true, retentionPeriod: Duration.days(14) });
    Validations.of(dlq).acknowledge({ id: 'AwsSolutions-SQS3', reason: 'This queue is the dead-letter queue of the audit stream.' });
    props.handler.addEventSource(new DynamoEventSource(props.table, {
      startingPosition: lambda.StartingPosition.TRIM_HORIZON, batchSize: 25, retryAttempts: 5, bisectBatchOnError: true, onFailure: new SqsDlq(dlq),
      filters: [lambda.FilterCriteria.filter({ eventName: lambda.FilterRule.or('INSERT', 'MODIFY'), dynamodb: { Keys: { pk: { S: lambda.FilterRule.beginsWith(AUDIT_PREFIX) } } } })],
    }));
  }
}
