import { CfnOutput, Stack, StackProps } from 'aws-cdk-lib';
import * as athena from 'aws-cdk-lib/aws-athena';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as s3tables from 'aws-cdk-lib/aws-s3tables';
import { Construct } from 'constructs';
import { pickRemovalPolicy } from './foundation-stack';
import { StageConfig } from './stage-config';

export const NAMESPACE = 'ceap';
export const SCAN_LIMIT_BYTES = 1024 * 1024 * 1024;

export interface DataStackProps extends StackProps {
  config: StageConfig;
  key: kms.IKey;
  artifacts: s3.IBucket;
}

export class DataStack extends Stack {
  readonly tableBucketArn: string;
  readonly workgroup: string;

  constructor(scope: Construct, id: string, props: DataStackProps) {
    super(scope, id, props);
    const { config, key, artifacts } = props;
    const tableBucket = new s3tables.CfnTableBucket(this, 'TableBucket', {
      tableBucketName: `ceap-${config.stage}-tables`,
      encryptionConfiguration: { sseAlgorithm: 'aws:kms', kmsKeyArn: key.keyArn },
    });
    tableBucket.applyRemovalPolicy(pickRemovalPolicy(config));
    new s3tables.CfnNamespace(this, 'Namespace', {
      namespace: NAMESPACE,
      tableBucketArn: tableBucket.attrTableBucketArn,
    });
    const workgroup = new athena.CfnWorkGroup(this, 'Workgroup', {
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
    this.tableBucketArn = tableBucket.attrTableBucketArn;
    this.workgroup = workgroup.name;
    new CfnOutput(this, 'TableBucketArn', { key: 'TableBucketArn', value: this.tableBucketArn });
    new CfnOutput(this, 'AthenaWorkgroup', { key: 'AthenaWorkgroup', value: this.workgroup });
  }
}
