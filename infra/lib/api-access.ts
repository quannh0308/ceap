import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as s3 from 'aws-cdk-lib/aws-s3';
import { UPLOADS_PREFIX } from './ingest-jobs';
import { StageConfig } from './stage-config';

export interface ApiAccessProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  landing: s3.IBucket;
  artifacts: s3.IBucket;
  workgroup: string;
  tableCatalog: string;
  tableBucketArn: string;
}

export function buildApiStatements(props: ApiAccessProps): iam.PolicyStatement[] {
  const { config } = props;
  const arn = (service: string, resource: string) => `arn:aws:${service}:${config.region}:${config.account}:${resource}`;
  return [
    new iam.PolicyStatement({
      actions: ['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:PutItem'],
      resources: [props.table.tableArn],
    }),
    new iam.PolicyStatement({
      actions: ['kms:Decrypt', 'kms:Encrypt', 'kms:GenerateDataKey'],
      resources: [props.key.keyArn],
    }),
    new iam.PolicyStatement({
      actions: ['s3:PutObject'],
      resources: [props.landing.arnForObjects(`${UPLOADS_PREFIX}*`)],
    }),
    new iam.PolicyStatement({
      actions: ['athena:StartQueryExecution', 'athena:GetQueryExecution', 'athena:GetQueryResults'],
      resources: [arn('athena', `workgroup/${props.workgroup}`)],
    }),
    new iam.PolicyStatement({
      actions: ['s3:GetObject', 's3:PutObject', 's3:GetBucketLocation', 's3:ListBucket'],
      resources: [props.artifacts.bucketArn, props.artifacts.arnForObjects('athena/*')],
    }),
    new iam.PolicyStatement({
      actions: ['glue:GetCatalog', 'glue:GetDatabase', 'glue:GetTable'],
      resources: [
        arn('glue', 'catalog'),
        arn('glue', `catalog/${props.tableCatalog}`),
        arn('glue', `database/${props.tableCatalog}/*`),
        arn('glue', `table/${props.tableCatalog}/*`),
      ],
    }),
    new iam.PolicyStatement({ actions: ['lakeformation:GetDataAccess'], resources: ['*'] }),
    new iam.PolicyStatement({
      actions: ['s3tables:GetTableMetadataLocation', 's3tables:GetTableData'],
      resources: [`${props.tableBucketArn}/table/*`],
    }),
  ];
}
