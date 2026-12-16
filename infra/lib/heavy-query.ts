import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import { Construct } from 'constructs';
import { buildQueryStatements } from './api-access';
import { HEAVY_RESULTS_PREFIX, heavyWorkgroupName } from './data-stack';
import { StageConfig } from './stage-config';

export function heavyQueryName(config: StageConfig): string {
  return `ceap-${config.stage}-heavy-query`;
}

export interface HeavyQueryProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  artifacts: s3.IBucket;
  landing: s3.IBucket;
  tableCatalog: string;
  tableBucketArn: string;
  code: lambda.Code;
  removalPolicy: RemovalPolicy;
}

/** buildHeavyQueryStatements lets the runner read the lake through the heavy workgroup only, and hold its budget. */
export function buildHeavyQueryStatements(props: HeavyQueryProps): iam.PolicyStatement[] {
  const reads = buildQueryStatements({ ...props, workgroup: heavyWorkgroupName(props.config) })
    .filter((st) => !st.resources.some((r) => r.includes('athena/*') || r.includes('replay')));
  return [
    ...reads,
    new iam.PolicyStatement({
      actions: ['s3:GetObject', 's3:PutObject', 's3:GetBucketLocation', 's3:ListBucket'],
      resources: [props.artifacts.bucketArn, props.artifacts.arnForObjects(`${HEAVY_RESULTS_PREFIX}*`)],
    }),
    new iam.PolicyStatement({
      actions: ['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:UpdateItem', 'dynamodb:TransactWriteItems', 'dynamodb:PutItem'],
      resources: [props.table.tableArn, `${props.table.tableArn}/index/*`],
    }),
    new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:Encrypt', 'kms:GenerateDataKey'], resources: [props.key.keyArn] }),
  ];
}

/** HeavyQuery is the only caller of the heavy workgroup: it holds a query's estimate on its unit before the query starts. */
export class HeavyQuery extends Construct {
  readonly fn: lambda.Function;

  constructor(scope: Construct, id: string, props: HeavyQueryProps) {
    super(scope, id);
    const name = heavyQueryName(props.config);
    const logGroup = new logs.LogGroup(this, 'Logs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    const role = new iam.Role(this, 'Role', { assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [`${logGroup.logGroupArn}:*`] }));
    buildHeavyQueryStatements(props).forEach((st) => role.addToPolicy(st));
    Validations.of(role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'The runner reads the lake tables of the stage catalog, writes results under athena-heavy/, holds budgets through the state table indexes, and X-Ray and Lake Formation need *.',
    });
    this.fn = new lambda.Function(this, 'Function', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      handler: 'bootstrap',
      code: props.code,
      role,
      memorySize: 512,
      timeout: Duration.minutes(15),
      logGroup,
      tracing: lambda.Tracing.ACTIVE,
      environment: {
        CEAP_TABLE_NAME: props.table.tableName,
        CEAP_DATA_JOBS_USD: String(props.config.limits.dataJobsUsd),
        CEAP_HEAVY_WORKGROUP: heavyWorkgroupName(props.config),
        CEAP_TABLE_CATALOG: props.tableCatalog,
      },
    });
  }
}
