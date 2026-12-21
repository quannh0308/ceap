import * as path from 'path';
import { Validations } from 'aws-cdk-lib';
import * as glue from 'aws-cdk-lib/aws-glue';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as assets from 'aws-cdk-lib/aws-s3-assets';
import { Construct } from 'constructs';
import { GLUE_VERSION, JOBS_DIR } from './ingest-jobs';
import { SlotRole, SlotRoleProps, buildSlotDenials } from './slot-role';
import { StageConfig } from './stage-config';

export const BLOCK_APPS_PREFIX = 'block-apps/';
export const BLOCK_IN_PREFIX = 'block-in/';
export const BLOCK_OUT_PREFIX = 'block-out/';
export const BLOCK_APP_CONCURRENCY = 3;
export const BLOCK_APP_TIMEOUT_MINUTES = 60;
/** Services a block app never calls, whatever another statement allows. */
export const BLOCK_APP_DENIED_SERVICES = ['secretsmanager', 'dynamodb', 'lambda', 'states', 'sns', 'sqs', 'ses', 'events', 'bedrock', 'athena', 'execute-api'];
/** Prefixes of the artifacts bucket a block app never reads or writes. */
export const BLOCK_APP_DENIED_PREFIXES = ['executions/', 'recipes/', 'slot-models/', 'models/', 'apps/'];

export function blockAppJobName(config: StageConfig): string {
  return `ceap-${config.stage}-block-app`;
}

export function blockRoleName(config: StageConfig): string {
  return `ceap-${config.stage}-block-${config.region}`;
}

export interface BlockAppProps {
  slotProps: SlotRoleProps;
  slot: SlotRole;
}

/**
 * BlockApp is where a code app fills a recipe block: a role that reads only the pinned bundles and the per-run input
 * copies CEAP writes, writes only block-out/, and runs in the slot subnet with no route to the internet.
 */
export class BlockApp extends Construct {
  readonly role: iam.Role;
  readonly jobName: string;

  constructor(scope: Construct, id: string, props: BlockAppProps) {
    super(scope, id);
    const { config } = props.slotProps;
    this.role = new iam.Role(this, 'Role', { roleName: blockRoleName(config), assumedBy: new iam.ServicePrincipal('glue.amazonaws.com') });
    const subnet = props.slot.vpc.isolatedSubnets[0];
    for (const s of [...buildBlockAppStatements(props.slotProps, subnet.subnetId, props.slot.securityGroupId), ...buildBlockAppDenials(props.slotProps)]) {
      this.role.addToPolicy(s);
    }
    props.slotProps.library.grantRead(this.role);
    const script = new assets.Asset(this, 'Loader', { path: path.join(JOBS_DIR, 'glue', 'block_app.py') });
    script.grantRead(this.role);
    this.jobName = blockAppJobName(config);
    const job = new glue.CfnJob(this, 'Job', {
      name: this.jobName,
      role: this.role.roleArn,
      glueVersion: GLUE_VERSION,
      command: { name: 'glueetl', pythonVersion: '3', scriptLocation: script.s3ObjectUrl },
      workerType: 'G.1X',
      numberOfWorkers: 2,
      timeout: BLOCK_APP_TIMEOUT_MINUTES,
      maxRetries: 0,
      executionProperty: { maxConcurrentRuns: BLOCK_APP_CONCURRENCY },
      connections: { connections: [props.slot.connectionName] },
      securityConfiguration: props.slotProps.securityConfiguration,
      defaultArguments: {
        '--extra-py-files': props.slotProps.library.s3ObjectUrl,
        '--artifacts_bucket': props.slotProps.artifacts.bucketName,
        '--landing_bucket': props.slotProps.landing.bucketName,
        '--stage': config.stage,
      },
    });
    job.addPropertyOverride('JobRunQueuingEnabled', true);
    Validations.of(this.role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'Wildcards are held to the block-apps, block-in and block-out prefixes, the Glue log groups, the asset objects CDK grants and the network interface describes Glue needs.',
    });
  }
}

export function buildBlockAppStatements(props: SlotRoleProps, subnetId: string, groupId: string): iam.PolicyStatement[] {
  const { config } = props;
  const arn = (service: string, resource: string) => `arn:aws:${service}:${config.region}:${config.account}:${resource}`;
  return [
    new iam.PolicyStatement({ sid: 'Inputs', actions: ['s3:GetObject'], resources: [props.artifacts.arnForObjects(`${BLOCK_APPS_PREFIX}*`), props.artifacts.arnForObjects(`${BLOCK_IN_PREFIX}*`)] }),
    new iam.PolicyStatement({ sid: 'Output', actions: ['s3:PutObject'], resources: [props.artifacts.arnForObjects(`${BLOCK_OUT_PREFIX}*`)] }),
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

/** buildBlockAppDenials add to the slot denials: the run outputs, the model and recipe prefixes, and every secret, table and send path. */
export function buildBlockAppDenials(props: SlotRoleProps): iam.PolicyStatement[] {
  return [
    ...buildSlotDenials(props),
    new iam.PolicyStatement({ sid: 'DenyRunPrefixes', effect: iam.Effect.DENY, actions: ['s3:*'], resources: BLOCK_APP_DENIED_PREFIXES.map((p) => props.artifacts.arnForObjects(`${p}*`)) }),
    new iam.PolicyStatement({ sid: 'DenyServices', effect: iam.Effect.DENY, actions: BLOCK_APP_DENIED_SERVICES.map((s) => `${s}:*`), resources: ['*'] }),
  ];
}

/** buildBlockRunAppStatements let the block runner write an app's input copy, read its output, and read the bundles. */
export function buildBlockRunAppStatements(artifacts: s3.IBucket): iam.PolicyStatement[] {
  return [
    new iam.PolicyStatement({ actions: ['s3:PutObject', 's3:GetObject', 's3:DeleteObject'], resources: [artifacts.arnForObjects(`${BLOCK_IN_PREFIX}*`)] }),
    new iam.PolicyStatement({ actions: ['s3:GetObject', 's3:DeleteObject'], resources: [artifacts.arnForObjects(`${BLOCK_OUT_PREFIX}*`)] }),
    new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [artifacts.arnForObjects(`${BLOCK_APPS_PREFIX}*`)] }),
  ];
}

/** buildBlockAppApiStatements let the API store an uploaded bundle and read it back. */
export function buildBlockAppApiStatements(artifacts: s3.IBucket): iam.PolicyStatement[] {
  return [new iam.PolicyStatement({ actions: ['s3:PutObject', 's3:GetObject'], resources: [artifacts.arnForObjects(`${BLOCK_APPS_PREFIX}*`)] })];
}

/** buildRecipeJobAppStatements let the recipe jobs write a features app's input copy, start the block app job and read what the app wrote. */
export function buildRecipeJobAppStatements(config: StageConfig, artifacts: s3.IBucket): iam.PolicyStatement[] {
  const job = `arn:aws:glue:${config.region}:${config.account}:job/${blockAppJobName(config)}`;
  return [
    new iam.PolicyStatement({ sid: 'FeaturesAppCopy', actions: ['s3:PutObject'], resources: [artifacts.arnForObjects(`${BLOCK_IN_PREFIX}*`)] }),
    new iam.PolicyStatement({ sid: 'FeaturesAppOutput', actions: ['s3:GetObject'], resources: [artifacts.arnForObjects(`${BLOCK_OUT_PREFIX}*`)] }),
    new iam.PolicyStatement({ sid: 'FeaturesAppJob', actions: ['glue:StartJobRun', 'glue:GetJobRun', 'glue:BatchStopJobRun'], resources: [job] }),
  ];
}
