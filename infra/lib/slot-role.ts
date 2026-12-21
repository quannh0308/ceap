import * as fs from 'fs';
import * as path from 'path';
import { Validations } from 'aws-cdk-lib';
import * as ec2 from 'aws-cdk-lib/aws-ec2';
import * as glue from 'aws-cdk-lib/aws-glue';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as s3tables from 'aws-cdk-lib/aws-s3tables';
import * as assets from 'aws-cdk-lib/aws-s3-assets';
import { Construct } from 'constructs';
import { APPS_DIR } from './app-stack';
import { pickRemovalPolicy } from './foundation-stack';
import { GLUE_VERSION, IMPORTS_PREFIX, JOBS_DIR, MODELS_PREFIX, TABLE_CATALOG, UPLOADS_PREFIX } from './ingest-jobs';
import { StageConfig } from './stage-config';

export const SLOT_NAMESPACE = 'ceap_slot';
export const SLOT_MODELS_PREFIX = 'slot-models/';
export const SLOT_TIMEOUT_MINUTES = 120;
export const SLOT_CIDR = '10.44.0.0/24';
/** Read and write actions a slot run needs on its own tables, all in the slot table bucket. */
export const SLOT_TABLE_ACTIONS = [
  's3tables:GetNamespace', 's3tables:ListTables', 's3tables:CreateTable', 's3tables:GetTable', 's3tables:GetTableMetadataLocation',
  's3tables:UpdateTableMetadataLocation', 's3tables:GetTableData', 's3tables:PutTableData', 's3tables:DeleteTable',
];

export function slotRoleName(config: StageConfig): string {
  return `ceap-${config.stage}-slot-${config.region}`;
}

export function slotBucketName(config: StageConfig): string {
  return `ceap-${config.stage}-slot`;
}

export function slotBucketArn(config: StageConfig): string {
  return `arn:aws:s3tables:${config.region}:${config.account}:bucket/${slotBucketName(config)}`;
}

export function slotJobName(config: StageConfig): string {
  return `ceap-${config.stage}-slot`;
}

/** A stage app the catalog ships: its folder, and the entry file of each stage it fills. */
export interface StageApp {
  id: string;
  entries: Record<string, string>;
}

export function listStageApps(dir: string = APPS_DIR): StageApp[] {
  return fs.readdirSync(dir, { withFileTypes: true })
    .filter((e) => e.isDirectory() && fs.existsSync(path.join(dir, e.name, 'app.yaml')))
    .map((e) => readStageApp(e.name, fs.readFileSync(path.join(dir, e.name, 'app.yaml'), 'utf8')))
    .filter((a): a is StageApp => a !== undefined)
    .sort((a, b) => a.id.localeCompare(b.id));
}

function readStageApp(id: string, manifest: string): StageApp | undefined {
  const entries: Record<string, string> = {};
  for (const m of manifest.matchAll(/- stage:\s*(features|model)\s*\n(?:\s+[a-zA-Z]+:.*\n)*?\s+entry:\s*(\S+)/g)) {
    entries[m[1]] = m[2];
  }
  return Object.keys(entries).length > 0 ? { id, entries } : undefined;
}

export interface SlotRoleProps {
  config: StageConfig;
  key: kms.IKey;
  landing: s3.IBucket;
  artifacts: s3.IBucket;
  tableBucketArn: string;
  tableBucketName: string;
  library: assets.Asset;
  securityConfiguration: string;
  apps?: StageApp[];
}

/**
 * SlotRole is where a stage app runs: a role that reads only the slot input and writes only its own output and its
 * slot-models prefix, a Glue job that runs one slot at a time, and a subnet with no route to the internet. The shared
 * Glue role reads landing and every lake table, so it never runs an app.
 */
export class SlotRole extends Construct {
  readonly role: iam.Role;
  readonly jobName: string;
  readonly connectionName: string;
  readonly vpc: ec2.Vpc;
  readonly securityGroupId: string;
  /** The code archive of each stage app, keyed by app id. */
  readonly appCode: Record<string, string> = {};
  readonly apps: StageApp[];
  readonly namespace: s3tables.CfnNamespace;

  constructor(scope: Construct, id: string, props: SlotRoleProps) {
    super(scope, id);
    const { config } = props;
    this.apps = props.apps ?? listStageApps();
    const bucket = new s3tables.CfnTableBucket(this, 'Tables', {
      tableBucketName: slotBucketName(config),
      encryptionConfiguration: { sseAlgorithm: 'aws:kms', kmsKeyArn: props.key.keyArn },
    });
    bucket.applyRemovalPolicy(pickRemovalPolicy(config));
    this.namespace = new s3tables.CfnNamespace(this, 'Namespace', { namespace: SLOT_NAMESPACE, tableBucketArn: bucket.attrTableBucketArn });
    this.vpc = this.createNetwork(config);
    const group = this.createGroup();
    this.securityGroupId = group.securityGroupId;
    this.connectionName = `ceap-${config.stage}-slot`;
    const subnet = this.vpc.isolatedSubnets[0];
    new glue.CfnConnection(this, 'Connection', {
      catalogId: config.account,
      connectionInput: {
        name: this.connectionName,
        connectionType: 'NETWORK',
        description: 'Private subnet with no NAT gateway; S3, Glue, S3 Tables, Lake Formation, STS and Logs through VPC endpoints only.',
        physicalConnectionRequirements: { subnetId: subnet.subnetId, availabilityZone: subnet.availabilityZone, securityGroupIdList: [group.securityGroupId] },
      },
    });
    this.role = new iam.Role(this, 'Role', { roleName: slotRoleName(config), assumedBy: new iam.ServicePrincipal('glue.amazonaws.com') });
    for (const s of [...buildSlotStatements(props, subnet.subnetId, group.securityGroupId), ...buildSlotDenials(props)]) {
      this.role.addToPolicy(s);
    }
    props.library.grantRead(this.role);
    for (const app of this.apps) {
      const code = new assets.Asset(this, `App-${app.id}`, { path: path.join(APPS_DIR, app.id), exclude: ['**/__pycache__', '**/*.pyc'] });
      code.grantRead(this.role);
      this.appCode[app.id] = code.s3ObjectUrl;
    }
    this.jobName = this.createJob(props);
    Validations.of(this.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'Wildcards are held to the ceap_slot namespace by condition, the slot-models prefix, the Glue log groups, the asset objects CDK grants and the network interface describes Glue needs.',
    });
  }

  // createJob is the one Glue job slot apps run in: one run at a time, inside the slot connection.
  private createJob(props: SlotRoleProps): string {
    const { config } = props;
    const script = new assets.Asset(this, 'Script', { path: path.join(JOBS_DIR, 'glue', 'slot.py') });
    script.grantRead(this.role);
    const name = slotJobName(config);
    new glue.CfnJob(this, 'Job', {
      name,
      role: this.role.roleArn,
      glueVersion: GLUE_VERSION,
      command: { name: 'glueetl', pythonVersion: '3', scriptLocation: script.s3ObjectUrl },
      workerType: 'G.1X',
      numberOfWorkers: 2,
      timeout: SLOT_TIMEOUT_MINUTES,
      maxRetries: 0,
      executionProperty: { maxConcurrentRuns: 1 },
      connections: { connections: [this.connectionName] },
      securityConfiguration: props.securityConfiguration,
      defaultArguments: {
        '--datalake-formats': 'iceberg',
        '--extra-py-files': props.library.s3ObjectUrl,
        '--catalog': TABLE_CATALOG,
        '--catalog_id': `${config.account}:${TABLE_CATALOG}/${props.tableBucketName}`,
        '--slot_catalog_id': `${config.account}:${TABLE_CATALOG}/${slotBucketName(config)}`,
        '--warehouse': props.artifacts.s3UrlForObject('warehouse/'),
        '--artifacts_bucket': props.artifacts.bucketName,
      },
    });
    return name;
  }

  private createNetwork(config: StageConfig): ec2.Vpc {
    const vpc = new ec2.Vpc(this, 'Vpc', {
      vpcName: `ceap-${config.stage}-slot`,
      ipAddresses: ec2.IpAddresses.cidr(SLOT_CIDR),
      availabilityZones: [`${config.region}a`],
      natGateways: 0,
      subnetConfiguration: [{ name: 'slot', subnetType: ec2.SubnetType.PRIVATE_ISOLATED, cidrMask: 25 }],
    });
    const flowLogs = new logs.LogGroup(this, 'FlowLogs', { retention: logs.RetentionDays.ONE_MONTH });
    vpc.addFlowLog('Flow', { destination: ec2.FlowLogDestination.toCloudWatchLogs(flowLogs), trafficType: ec2.FlowLogTrafficType.REJECT });
    vpc.addGatewayEndpoint('S3', { service: ec2.GatewayVpcEndpointAwsService.S3 });
    const endpoints: [string, ec2.IInterfaceVpcEndpointService][] = [
      ['Glue', ec2.InterfaceVpcEndpointAwsService.GLUE],
      ['Logs', ec2.InterfaceVpcEndpointAwsService.CLOUDWATCH_LOGS],
      ['LakeFormation', ec2.InterfaceVpcEndpointAwsService.LAKE_FORMATION],
      ['Sts', ec2.InterfaceVpcEndpointAwsService.STS],
      ['S3Tables', new ec2.InterfaceVpcEndpointService(`com.amazonaws.${config.region}.s3tables`, 443)],
    ];
    const reach = new ec2.SecurityGroup(this, 'EndpointGroup', { vpc, allowAllOutbound: false, description: 'The slot VPC endpoints: HTTPS from the slot subnet' });
    reach.addIngressRule(ec2.Peer.ipv4(SLOT_CIDR), ec2.Port.tcp(443), 'HTTPS from the slot subnet');
    for (const [name, service] of endpoints) {
      vpc.addInterfaceEndpoint(name, { service, privateDnsEnabled: true, open: false, securityGroups: [reach] });
    }
    return vpc;
  }

  // createGroup lets the Glue workers talk to each other and to the endpoints in the subnet, and nowhere else.
  private createGroup(): ec2.SecurityGroup {
    const group = new ec2.SecurityGroup(this, 'Group', { vpc: this.vpc, allowAllOutbound: false, description: 'Slot Glue workers: each other and the VPC endpoints only' });
    group.addIngressRule(group, ec2.Port.allTraffic(), 'Glue workers reach each other');
    group.addEgressRule(group, ec2.Port.allTraffic(), 'Glue workers reach each other');
    group.addEgressRule(ec2.Peer.anyIpv4(), ec2.Port.tcp(443), 'HTTPS reaches only the routes the subnet has: the endpoints and the S3 gateway');
    return group;
  }
}

export function buildSlotStatements(props: SlotRoleProps, subnetId: string, groupId: string): iam.PolicyStatement[] {
  const { config } = props;
  const arn = (service: string, resource: string) => `arn:aws:${service}:${config.region}:${config.account}:${resource}`;
  const catalog = `${TABLE_CATALOG}/${slotBucketName(config)}`;
  const bucket = slotBucketArn(config);
  const tables = [bucket, `${bucket}/table/*`];
  return [
    new iam.PolicyStatement({
      sid: 'SlotModels',
      actions: ['s3:GetObject', 's3:PutObject'],
      resources: [props.artifacts.arnForObjects(`${SLOT_MODELS_PREFIX}*`)],
    }),
    new iam.PolicyStatement({ sid: 'SlotTables', actions: [...SLOT_TABLE_ACTIONS, 's3tables:GetTableBucket'], resources: tables }),
    new iam.PolicyStatement({
      sid: 'SlotCatalog',
      actions: ['glue:GetCatalog', 'glue:GetDatabase', 'glue:GetTable', 'glue:GetTables', 'glue:CreateTable', 'glue:UpdateTable', 'glue:DeleteTable'],
      resources: [arn('glue', 'catalog'), arn('glue', `catalog/${TABLE_CATALOG}`), arn('glue', `catalog/${catalog}`), arn('glue', `database/${catalog}/${SLOT_NAMESPACE}`), arn('glue', `table/${catalog}/${SLOT_NAMESPACE}/*`)],
    }),
    new iam.PolicyStatement({ sid: 'LakeAccess', actions: ['lakeformation:GetDataAccess'], resources: ['*'] }),
    new iam.PolicyStatement({ sid: 'Key', actions: ['kms:Decrypt', 'kms:GenerateDataKey', 'kms:Encrypt'], resources: [props.key.keyArn] }),
    new iam.PolicyStatement({
      sid: 'Logs',
      actions: ['logs:CreateLogGroup', 'logs:CreateLogStream', 'logs:PutLogEvents', 'logs:AssociateKmsKey'],
      resources: [arn('logs', 'log-group:/aws-glue/*')],
    }),
    new iam.PolicyStatement({ sid: 'Connection', actions: ['glue:GetConnection'], resources: [arn('glue', 'catalog'), arn('glue', `connection/ceap-${config.stage}-slot`)] }),
    new iam.PolicyStatement({
      sid: 'NetworkRead',
      actions: ['ec2:DescribeVpcEndpoints', 'ec2:DescribeRouteTables', 'ec2:DescribeNetworkInterfaces', 'ec2:DescribeSecurityGroups', 'ec2:DescribeSubnets', 'ec2:DescribeVpcAttribute'],
      resources: ['*'],
    }),
    new iam.PolicyStatement({
      sid: 'NetworkInterfaces',
      actions: ['ec2:CreateNetworkInterface', 'ec2:DeleteNetworkInterface', 'ec2:CreateTags', 'ec2:DeleteTags'],
      resources: [arn('ec2', 'network-interface/*'), arn('ec2', `subnet/${subnetId}`), arn('ec2', `security-group/${groupId}`)],
    }),
  ];
}

/** buildSlotDenials refuse landing, the models prefix, the CEAP lake namespace and the personal store, whatever else allows them. */
export function buildSlotDenials(props: SlotRoleProps): iam.PolicyStatement[] {
  const { config } = props;
  const arn = (service: string, resource: string) => `arn:aws:${service}:${config.region}:${config.account}:${resource}`;
  const catalog = `${TABLE_CATALOG}/${props.tableBucketName}`;
  const tables = [props.tableBucketArn, `${props.tableBucketArn}/table/*`];
  return [
    new iam.PolicyStatement({
      sid: 'DenyLanding',
      effect: iam.Effect.DENY,
      actions: ['s3:*'],
      resources: [props.landing.bucketArn, props.landing.arnForObjects(`${UPLOADS_PREFIX}*`), props.landing.arnForObjects(`${IMPORTS_PREFIX}*`)],
    }),
    new iam.PolicyStatement({ sid: 'DenyModels', effect: iam.Effect.DENY, actions: ['s3:*'], resources: [props.artifacts.arnForObjects(`${MODELS_PREFIX}*`)] }),
    new iam.PolicyStatement({ sid: 'DenyLakeTables', effect: iam.Effect.DENY, actions: ['s3tables:*'], resources: tables }),
    new iam.PolicyStatement({
      sid: 'DenyLakeCatalog',
      effect: iam.Effect.DENY,
      actions: ['glue:*'],
      resources: [arn('glue', `catalog/${catalog}`), arn('glue', `database/${catalog}/*`), arn('glue', `table/${catalog}/*`), arn('glue', `catalog/${TABLE_CATALOG}/ceap-${config.stage}-personal`), arn('glue', `database/${TABLE_CATALOG}/ceap-${config.stage}-personal/*`), arn('glue', `table/${TABLE_CATALOG}/ceap-${config.stage}-personal/*`)],
    }),
    new iam.PolicyStatement({
      sid: 'DenyPersonal',
      effect: iam.Effect.DENY,
      actions: ['s3tables:*', 'secretsmanager:*'],
      resources: [arn('s3tables', `bucket/ceap-${config.stage}-personal`), arn('s3tables', `bucket/ceap-${config.stage}-personal/*`), arn('secretsmanager', `secret:ceap/${config.stage}/*`)],
    }),
  ];
}

/** buildSlotJobStatements let the brain job write the slot input and read the app's output in the slot bucket. */
export function buildSlotJobStatements(config: StageConfig): iam.PolicyStatement[] {
  const arn = (service: string, resource: string) => `arn:aws:${service}:${config.region}:${config.account}:${resource}`;
  const catalog = `${TABLE_CATALOG}/${slotBucketName(config)}`;
  const bucket = slotBucketArn(config);
  return [
    new iam.PolicyStatement({ actions: ['s3tables:*'], resources: [bucket, `${bucket}/table/*`] }),
    new iam.PolicyStatement({
      actions: ['glue:GetCatalog', 'glue:GetDatabase', 'glue:GetTable', 'glue:GetTables', 'glue:CreateTable', 'glue:UpdateTable', 'glue:DeleteTable'],
      resources: [arn('glue', `catalog/${catalog}`), arn('glue', `database/${catalog}/*`), arn('glue', `table/${catalog}/*`)],
    }),
  ];
}
