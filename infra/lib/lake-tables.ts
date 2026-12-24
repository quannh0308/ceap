import { CfnResource, Validations } from 'aws-cdk-lib';
import * as firehose from 'aws-cdk-lib/aws-kinesisfirehose';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as s3tables from 'aws-cdk-lib/aws-s3tables';
import { Construct } from 'constructs';
import { pickRemovalPolicy } from './foundation-stack';
import { TABLE_CATALOG } from './ingest-jobs';
import { STREAM_TABLE_PERMISSIONS, grantDatabase, grantTables } from './lake-grants';
import { StageConfig } from './stage-config';

export const ACTIONS_ERRORS_PREFIX = 'firehose/actions-errors/';
export const RESULTS_ERRORS_PREFIX = 'firehose/results-errors/';

type Column = [name: string, type: string, required: boolean];
type Partition = [column: string, transform: string];

export const TARGET_LIST_COLUMNS: Column[] = [
  ['list_date', 'date', true],
  ['recipe_version', 'int', true],
  ['model_version', 'int', true],
  ['run_id', 'string', true],
  ['trigger', 'string', true],
  ['unit_kind', 'string', true],
  ['unit_key', 'string', true],
  ['arm', 'string', true],
  ['score', 'double', false],
  ['rank', 'int', false],
  ['reason', 'string', false],
  ['practice', 'boolean', true],
  ['sent_at', 'timestamp', false],
  ['send_status', 'string', false],
  ['drop_reason', 'string', false],
];

export const REJECTS_COLUMNS: Column[] = [
  ['list_date', 'date', true],
  ['recipe_version', 'int', true],
  ['run_id', 'string', true],
  ['unit_kind', 'string', true],
  ['unit_key', 'string', true],
  ['reason', 'string', true],
];

export const REJECTS_KEEP_DAYS = 90;

export function targetListTable(family: string, recipeId: string): string {
  return `ds_${family}__targets_${recipeId.replace(/-/g, '_')}`;
}

export function rejectsTable(family: string, recipeId: string): string {
  return `ds_${family}__rejects_${recipeId.replace(/-/g, '_')}`;
}

export const GAPS_COLUMNS: Column[] = [
  ['run_id', 'string', true],
  ['program', 'string', true],
  ['program_version', 'int', true],
  ['run_day', 'date', true],
  ['gap_id', 'string', true],
  ['subject', 'string', true],
  ['field', 'string', true],
  ['detail', 'string', false],
  ['eligible', 'boolean', true],
  ['excluded_reason', 'string', false],
  ['score', 'double', false],
  ['model_version', 'int', false],
  ['found_at', 'timestamp', true],
];

export const ACTIONS_COLUMNS: Column[] = [
  ['run_id', 'string', true],
  ['program', 'string', true],
  ['gap_id', 'string', true],
  ['subject', 'string', true],
  ['kind', 'string', true],
  ['note', 'string', false],
  ['status', 'string', true],
  ['action_id', 'string', false],
  ['confidence', 'double', false],
  ['dry_run', 'boolean', true],
  ['chosen_at', 'timestamp', true],
  ['executed_at', 'timestamp', false],
  ['p_success', 'double', false],
  ['cost', 'double', false],
  ['ev', 'double', false],
  ['person_key', 'string', false],
  ['arm', 'string', false],
  ['score', 'double', false],
  ['hold_status', 'string', false],
];

export const RESULTS_COLUMNS: Column[] = [
  ['result_id', 'string', true],
  ['run_id', 'string', true],
  ['action_id', 'string', false],
  ['program', 'string', true],
  ['gap_id', 'string', true],
  ['subject', 'string', true],
  ['field', 'string', true],
  ['kind', 'string', true],
  ['value', 'string', true],
  ['source', 'string', true],
  ['confidence', 'double', false],
  ['captured_at', 'timestamp', true],
];

export const OUTCOMES_COLUMNS: Column[] = [
  ['run_id', 'string', true],
  ['program', 'string', true],
  ['program_version', 'int', true],
  ['run_day', 'date', true],
  ['gap_id', 'string', true],
  ['subject', 'string', true],
  ['arm', 'string', true],
  ['kind', 'string', true],
  ['status', 'string', true],
  ['success', 'boolean', true],
  ['final', 'boolean', true],
  ['replayed', 'boolean', true],
  ['closed_by', 'string', false],
  ['time_to_fix_hours', 'double', false],
  ['window_end', 'date', true],
  ['measured_at', 'timestamp', true],
  ['amount', 'double', false],
  ['fraud_confirmed', 'boolean', false],
];

/** OBJECTS_COLUMNS is one row per object of an object set: key, size, type and probe columns, with the data version. */
export const OBJECTS_COLUMNS: Column[] = [
  ['data_version', 'int', true],
  ['key', 'string', true],
  ['bytes', 'long', true],
  ['format', 'string', false],
  ['content_sha256', 'string', true],
  ['width', 'int', false],
  ['height', 'int', false],
  ['duration_s', 'double', false],
  ['folders', 'string', false],
  ['skipped', 'string', false],
  ['loaded_at', 'timestamp', true],
];

/** SEGMENTS_COLUMNS is one row per span of a video object; a split keeps every span of one key on one side. */
export const SEGMENTS_COLUMNS: Column[] = [
  ['data_version', 'int', true],
  ['key', 'string', true],
  ['segment_id', 'string', true],
  ['start_s', 'double', true],
  ['end_s', 'double', true],
  ['event_time', 'timestamp', false],
];

/** EMBED_CACHE_COLUMNS holds one embedding per content hash and model, so a second run embeds only new values. */
export const EMBED_CACHE_COLUMNS: Column[] = [
  ['content_sha256', 'string', true],
  ['model_id', 'string', true],
  ['kind', 'string', true],
  ['dims', 'int', true],
  ['vector', 'string', true],
  ['masked', 'boolean', true],
  ['cost', 'double', false],
  ['embedded_at', 'timestamp', true],
];

/** KINDS_COLUMNS is the profile's input kind per column and data version, the table form of kinds.json. */
export const KINDS_COLUMNS: Column[] = [
  ['table_name', 'string', true],
  ['data_version', 'int', true],
  ['column_name', 'string', true],
  ['input_kind', 'string', true],
  ['why', 'string', false],
  ['event_time', 'boolean', true],
  ['profiled_at', 'timestamp', true],
];

export function objectsTable(family: string, table: string): string {
  return `ds_${family}__objects_${table.replace(/-/g, '_')}`;
}

export function segmentsTable(family: string, table: string): string {
  return `ds_${family}__segments_${table.replace(/-/g, '_')}`;
}

export function embedCacheTable(family: string): string {
  return `ds_${family}__embed_cache`;
}

export function kindsTable(family: string): string {
  return `ds_${family}__kinds`;
}

interface StreamSpec {
  id: string;
  table: string;
  errorPrefix: string;
  resource: s3tables.CfnTable;
}

export interface LakeTablesProps {
  config: StageConfig;
  key: kms.IKey;
  artifacts: s3.IBucket;
  tableBucketArn: string;
  tableBucketName: string;
  namespace: s3tables.CfnNamespace;
}

export class LakeTables extends Construct {
  readonly actionsStreamName: string;
  readonly actionsStreamArn: string;
  readonly resultsStreamName: string;
  readonly resultsStreamArn: string;

  constructor(scope: Construct, id: string, props: LakeTablesProps) {
    super(scope, id);
    this.createTable(props, 'Gaps', 'gaps', GAPS_COLUMNS, [['program', 'identity'], ['run_day', 'identity']]);
    const actions = this.createTable(props, 'Actions', 'actions', ACTIONS_COLUMNS, [
      ['program', 'identity'],
      ['chosen_at', 'day'],
    ]);
    const actionsStream = this.createStream(props, { id: 'Actions', table: 'actions', errorPrefix: ACTIONS_ERRORS_PREFIX, resource: actions });
    this.actionsStreamName = actionsStream.ref;
    this.actionsStreamArn = actionsStream.attrArn;
    const results = this.createTable(props, 'Results', 'results', RESULTS_COLUMNS, [
      ['program', 'identity'],
      ['captured_at', 'day'],
    ]);
    const resultsStream = this.createStream(props, { id: 'Results', table: 'results', errorPrefix: RESULTS_ERRORS_PREFIX, resource: results });
    this.resultsStreamName = resultsStream.ref;
    this.resultsStreamArn = resultsStream.attrArn;
    this.createTable(props, 'Outcomes', 'outcomes', OUTCOMES_COLUMNS, [['program', 'identity'], ['run_day', 'identity']]);
  }

  private createTable(props: LakeTablesProps, id: string, name: string, columns: Column[], parts: Partition[]): s3tables.CfnTable {
    const ids = new Map(columns.map(([column], n) => [column, n + 1]));
    const table = new s3tables.CfnTable(this, id, {
      tableBucketArn: props.tableBucketArn,
      namespace: props.namespace.namespace,
      tableName: name,
      openTableFormat: 'ICEBERG',
      icebergMetadata: {
        icebergSchema: {
          schemaFieldList: columns.map(([column, type, required]) => ({ id: ids.get(column), name: column, type, required })),
        },
        icebergPartitionSpec: {
          fields: parts.map(([column, transform], n) => ({
            fieldId: 1000 + n,
            name: transform === 'identity' ? column : `${column}_${transform}`,
            sourceId: ids.get(column) ?? 0,
            transform,
          })),
        },
      },
    });
    table.addResourceDependency(props.namespace);
    table.applyRemovalPolicy(pickRemovalPolicy(props.config));
    return table;
  }

  private createStream(props: LakeTablesProps, spec: StreamSpec): firehose.CfnDeliveryStream {
    const { config } = props;
    const name = `ceap-${config.stage}-${spec.table}`;
    const logGroup = new logs.LogGroup(this, `${spec.id}Logs`, {
      logGroupName: `/aws/kinesisfirehose/${name}`,
      retention: logs.RetentionDays.ONE_MONTH,
      removalPolicy: pickRemovalPolicy(config),
    });
    const stream = new logs.LogStream(this, `${spec.id}LogStream`, { logGroup, logStreamName: 'DestinationDelivery' });
    const role = this.createStreamRole(props, spec, name, logGroup);
    const logging = { enabled: true, logGroupName: logGroup.logGroupName, logStreamName: stream.logStreamName };
    const delivery = new firehose.CfnDeliveryStream(this, `${spec.id}Stream`, {
      deliveryStreamName: name,
      deliveryStreamType: 'DirectPut',
      deliveryStreamEncryptionConfigurationInput: { keyType: 'CUSTOMER_MANAGED_CMK', keyArn: props.key.keyArn },
      icebergDestinationConfiguration: {
        roleArn: role.roleArn,
        catalogConfiguration: { catalogArn: buildCatalogArn(config, props.tableBucketName) },
        destinationTableConfigurationList: [{ destinationDatabaseName: props.namespace.namespace, destinationTableName: spec.table }],
        bufferingHints: { intervalInSeconds: 60, sizeInMBs: 1 },
        retryOptions: { durationInSeconds: 300 },
        s3BackupMode: 'FailedDataOnly',
        cloudWatchLoggingOptions: logging,
        s3Configuration: {
          bucketArn: props.artifacts.bucketArn,
          roleArn: role.roleArn,
          errorOutputPrefix: spec.errorPrefix,
          encryptionConfiguration: { kmsEncryptionConfig: { awskmsKeyArn: props.key.keyArn } },
          cloudWatchLoggingOptions: logging,
        },
      },
    });
    delivery.node.addDependency(role);
    delivery.addResourceDependency(this.grantStreamTable(props, spec, role));
    return delivery;
  }

  private grantStreamTable(props: LakeTablesProps, spec: StreamSpec, role: iam.IRole): CfnResource {
    const grant = grantTables(this, `${spec.id}Grant`, {
      config: props.config,
      tableBucketName: props.tableBucketName,
      database: props.namespace.namespace,
      roleArn: role.roleArn,
      permissions: STREAM_TABLE_PERMISSIONS,
      table: spec.table,
    });
    grant.addResourceDependency(spec.resource);
    const database = grantDatabase(this, `${spec.id}DatabaseGrant`, {
      config: props.config,
      tableBucketName: props.tableBucketName,
      database: props.namespace.namespace,
      roleArn: role.roleArn,
      permissions: ['DESCRIBE'],
    });
    database.addResourceDependency(props.namespace);
    grant.addResourceDependency(database);
    return grant;
  }

  private createStreamRole(props: LakeTablesProps, spec: StreamSpec, name: string, logGroup: logs.ILogGroup): iam.Role {
    const role = new iam.Role(this, `${spec.id}Role`, {
      roleName: `${name}-firehose-${props.config.region}`,
      assumedBy: new iam.ServicePrincipal('firehose.amazonaws.com'),
    });
    for (const statement of buildStreamStatements(props, logGroup, spec.errorPrefix)) {
      role.addToPolicy(statement);
    }
    Validations.of(role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'Wildcards are limited to the error prefix of the artifacts bucket, the stage table catalog and the stream log group.',
    });
    return role;
  }
}

export function buildCatalogArn(config: StageConfig, tableBucketName: string): string {
  return `arn:aws:glue:${config.region}:${config.account}:catalog/${TABLE_CATALOG}/${tableBucketName}`;
}

export function buildStreamStatements(props: LakeTablesProps, logGroup: logs.ILogGroup, errorPrefix: string): iam.PolicyStatement[] {
  const { config } = props;
  const arn = (resource: string) => `arn:aws:glue:${config.region}:${config.account}:${resource}`;
  const catalog = `${TABLE_CATALOG}/${props.tableBucketName}`;
  return [
    new iam.PolicyStatement({
      actions: ['glue:GetTable', 'glue:GetDatabase', 'glue:UpdateTable'],
      resources: [
        arn('catalog'),
        arn(`catalog/${TABLE_CATALOG}`),
        arn(`catalog/${catalog}`),
        arn(`database/${catalog}/*`),
        arn(`table/${catalog}/*`),
      ],
    }),
    new iam.PolicyStatement({ actions: ['lakeformation:GetDataAccess'], resources: ['*'] }),
    new iam.PolicyStatement({
      actions: [
        's3tables:GetTable',
        's3tables:GetTableMetadataLocation',
        's3tables:UpdateTableMetadataLocation',
        's3tables:GetTableData',
        's3tables:PutTableData',
      ],
      resources: [`${props.tableBucketArn}/table/*`],
    }),
    new iam.PolicyStatement({ actions: ['s3tables:GetTableBucket', 's3tables:GetNamespace'], resources: [props.tableBucketArn] }),
    new iam.PolicyStatement({
      actions: ['s3:PutObject', 's3:AbortMultipartUpload', 's3:GetBucketLocation', 's3:ListBucket'],
      resources: [props.artifacts.bucketArn, props.artifacts.arnForObjects(`${errorPrefix}*`)],
    }),
    new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:GenerateDataKey'], resources: [props.key.keyArn] }),
    new iam.PolicyStatement({ actions: ['logs:PutLogEvents'], resources: [`${logGroup.logGroupArn}`] }),
  ];
}
