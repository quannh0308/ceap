import * as kms from 'aws-cdk-lib/aws-kms';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as assets from 'aws-cdk-lib/aws-s3-assets';
import * as s3tables from 'aws-cdk-lib/aws-s3tables';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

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

/** ObjectsImport is the object set import: manifest, segment rows or a listing, probes and the data version. Lane K of milestone 51 builds it; until then it adds no resource. */
export class ObjectsImport extends Construct {
  constructor(scope: Construct, id: string, readonly props: ObjectsImportProps) {
    super(scope, id);
  }
}
