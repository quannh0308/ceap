import * as path from 'path';
import { Duration, Validations } from 'aws-cdk-lib';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';
import { artifactsBucketName, artifactsKeyUse, MODEL_CACHE_PREFIX, SageMakerTrain } from './sagemaker-train';
import { SageMakerNetwork } from './sm-network';

export const IMAGE_REGISTRIES = ['683313688378', '763104351884'];

export function boundaryName(config: StageConfig): string {
  return `ceap-${config.stage}-sm-boundary`;
}

export function familyRolePath(config: StageConfig): string {
  return `/ceap/${config.stage}/sm/`;
}

export function brokerName(config: StageConfig): string {
  return `ceap-${config.stage}-sm-broker`;
}

export interface SageMakerRolesProps {
  config: StageConfig;
  /** Given, the boundary lets family roles read the code bundle, and the broker learns its object ARN. */
  train?: SageMakerTrain;
  /** Given, the recipe block Lambda gets the network, the broker and leave to ask it for a family role. */
  network?: SageMakerNetwork;
  blockRun?: lambda.Function;
  /** The broker's code; the default is the Go build of services/cmd/smroles. */
  brokerCode?: lambda.Code;
}

/**
 * SageMakerRoles is the permissions boundary every SageMaker family and app role sits under, and the family role
 * broker: a Lambda that may make, update and read roles only on the stage's SageMaker path and only with the boundary.
 * A family role reads and writes its own family's prefixes; the boundary caps every role at the lake and model
 * prefixes, the job network, logs and image pulls, so no family role can reach IAM, another bucket or the internet.
 */
export class SageMakerRoles extends Construct {
  readonly boundary: iam.ManagedPolicy;
  readonly broker: lambda.Function;

  constructor(scope: Construct, id: string, readonly props: SageMakerRolesProps) {
    super(scope, id);
    const { config } = props;
    const bucket = `arn:aws:s3:::${artifactsBucketName(config)}`;
    this.boundary = new iam.ManagedPolicy(this, 'Boundary', {
      managedPolicyName: boundaryName(config),
      description: 'The most any CEAP SageMaker family or app role may do',
      statements: this.boundaryStatements(bucket),
    });
    this.broker = this.makeBroker(bucket);
    if (props.blockRun) {
      this.broker.grantInvoke(props.blockRun);
      Validations.of(props.blockRun.role ?? props.blockRun).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Invoking the broker covers its versions (:*).' });
      props.blockRun.addEnvironment('CEAP_SM_BROKER', this.broker.functionName);
      if (props.network) {
        props.blockRun.addEnvironment('CEAP_SM_SUBNETS', props.network.subnetIds.join(','));
        props.blockRun.addEnvironment('CEAP_SM_SECURITY_GROUPS', props.network.securityGroupIds.join(','));
      }
    }
    Validations.of(this.boundary).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'The boundary caps roles at stage prefixes; ENI, log and image actions take * or registry wildcards.' });
  }

  private boundaryStatements(bucket: string): iam.PolicyStatement[] {
    const { config, train } = this.props;
    const landing = `arn:aws:s3:::ceap-${config.stage}-landing-${config.account}`;
    const reads = [`${bucket}/sagemaker/*`, `${bucket}/${MODEL_CACHE_PREFIX}/*`, `${landing}/*`];
    const listed = [bucket, landing];
    if (train) {
      reads.push(train.code.bucket.arnForObjects(train.code.s3ObjectKey));
      listed.push(train.code.bucket.bucketArn);
    }
    return [
      new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: reads }),
      new iam.PolicyStatement({ actions: ['s3:PutObject', 's3:AbortMultipartUpload'], resources: [`${bucket}/sagemaker/*`, `${bucket}/models/*`] }),
      new iam.PolicyStatement({ actions: ['s3:ListBucket'], resources: listed }),
      artifactsKeyUse(config),
      new iam.PolicyStatement({
        actions: ['ec2:CreateNetworkInterface', 'ec2:CreateNetworkInterfacePermission', 'ec2:DeleteNetworkInterface', 'ec2:DeleteNetworkInterfacePermission',
          'ec2:DescribeNetworkInterfaces', 'ec2:DescribeVpcs', 'ec2:DescribeDhcpOptions', 'ec2:DescribeSubnets', 'ec2:DescribeSecurityGroups'],
        resources: ['*'],
      }),
      new iam.PolicyStatement({ actions: ['ecr:GetAuthorizationToken', 'cloudwatch:PutMetricData'], resources: ['*'] }),
      new iam.PolicyStatement({
        actions: ['ecr:BatchGetImage', 'ecr:GetDownloadUrlForLayer', 'ecr:BatchCheckLayerAvailability'],
        resources: IMAGE_REGISTRIES.map((r) => `arn:aws:ecr:${config.region}:${r}:repository/*`),
      }),
      new iam.PolicyStatement({
        actions: ['logs:CreateLogGroup', 'logs:CreateLogStream', 'logs:PutLogEvents', 'logs:DescribeLogStreams'],
        resources: [`arn:aws:logs:${config.region}:${config.account}:log-group:/aws/sagemaker/*`],
      }),
    ];
  }

  private makeBroker(bucket: string): lambda.Function {
    const { config, train } = this.props;
    const rolePath = `arn:aws:iam::${config.account}:role${familyRolePath(config)}*`;
    const logGroup = new logs.LogGroup(this, 'BrokerLogs', { logGroupName: `/aws/lambda/${brokerName(config)}`, retention: logs.RetentionDays.ONE_MONTH });
    const fnRole = new iam.Role(this, 'BrokerRole', { roleName: brokerName(config), assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    fnRole.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [`${logGroup.logGroupArn}:*`] }));
    const fn = new lambda.Function(this, 'Broker', {
      functionName: brokerName(config),
      role: fnRole,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      handler: 'bootstrap',
      code: this.props.brokerCode ?? lambda.Code.fromAsset(path.join(__dirname, '..', '..', 'services', 'build', 'smroles')),
      timeout: Duration.minutes(5),
      memorySize: 256,
      logGroup,
      description: 'Makes and updates CEAP SageMaker family roles under the stage boundary',
      environment: {
        CEAP_STAGE: config.stage, CEAP_ACCOUNT: config.account, CEAP_ARTIFACTS_BUCKET: artifactsBucketName(config),
        CEAP_SM_BOUNDARY: this.boundary.managedPolicyArn, CEAP_ARTIFACTS_KEY: `alias/ceap-${config.stage}`,
        CEAP_SM_CODE_ARN: train ? train.code.bucket.arnForObjects(train.code.s3ObjectKey) : `${bucket}/sagemaker-code/*`,
        CEAP_SM_CACHE_PREFIX: MODEL_CACHE_PREFIX,
      },
    });
    fn.addToRolePolicy(new iam.PolicyStatement({
      actions: ['iam:CreateRole'], resources: [rolePath],
      conditions: { StringEquals: { 'iam:PermissionsBoundary': this.boundary.managedPolicyArn } },
    }));
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['iam:PutRolePolicy', 'iam:TagRole'], resources: [rolePath] }));
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['iam:GetRole', 'iam:GetRolePolicy'], resources: [rolePath, `arn:aws:iam::${config.account}:role/ceap-${config.stage}-sm-*`] }));
    fn.addToRolePolicy(new iam.PolicyStatement({ actions: ['iam:ListRoles'], resources: ['*'] }));
    new events.Rule(this, 'Daily', { ruleName: `ceap-${config.stage}-sm-broker-daily`, schedule: events.Schedule.cron({ minute: '20', hour: '3' }), targets: [new targets.LambdaFunction(fn)] });
    Validations.of(fnRole).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'The broker reaches only roles on the stage SageMaker path; ListRoles takes *.' });
    return fn;
  }
}
