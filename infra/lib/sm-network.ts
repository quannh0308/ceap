import { RemovalPolicy } from 'aws-cdk-lib';
import * as ec2 from 'aws-cdk-lib/aws-ec2';
import * as logs from 'aws-cdk-lib/aws-logs';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

/** The interface endpoints every SageMaker job, endpoint and app needs with no internet, plus the S3 gateway. */
export const SM_INTERFACE_ENDPOINTS = ['sagemaker.api', 'sagemaker.runtime', 'ecr.api', 'ecr.dkr', 'logs', 'sts', 'kms', 'bedrock-runtime'] as const;
export const SM_GATEWAY_ENDPOINTS = ['s3'] as const;
export const SM_ZONES = 2;
export const SM_CIDR = '10.51.0.0/20';

export interface SageMakerNetworkProps {
  config: StageConfig;
}

/**
 * SageMakerNetwork is the private network of CEAP's SageMaker jobs, endpoints and apps: isolated subnets in two zones
 * with no internet gateway and no NAT, the endpoints above and one security group. Images come pinned from AWS
 * registries through the ECR endpoints and bases come from the model cache through the S3 gateway.
 */
export class SageMakerNetwork extends Construct {
  readonly subnetIds: string[] = [];
  readonly securityGroupIds: string[] = [];
  readonly vpc: ec2.Vpc;
  readonly jobs: ec2.SecurityGroup;

  constructor(scope: Construct, id: string, readonly props: SageMakerNetworkProps) {
    super(scope, id);
    const flowLogs = new logs.LogGroup(this, 'FlowLogs', {
      logGroupName: `/ceap/${props.config.stage}/sagemaker-network`, retention: logs.RetentionDays.ONE_MONTH,
      removalPolicy: props.config.removal === 'retain' ? RemovalPolicy.RETAIN : RemovalPolicy.DESTROY,
    });
    this.vpc = new ec2.Vpc(this, 'Vpc', {
      vpcName: `ceap-${props.config.stage}-sagemaker`,
      ipAddresses: ec2.IpAddresses.cidr(SM_CIDR),
      maxAzs: SM_ZONES,
      natGateways: 0,
      subnetConfiguration: [{ name: 'jobs', subnetType: ec2.SubnetType.PRIVATE_ISOLATED, cidrMask: 23 }],
      flowLogs: { all: { destination: ec2.FlowLogDestination.toCloudWatchLogs(flowLogs), trafficType: ec2.FlowLogTrafficType.REJECT } },
      gatewayEndpoints: { s3: { service: ec2.GatewayVpcEndpointAwsService.S3 } },
    });
    this.jobs = new ec2.SecurityGroup(this, 'Jobs', {
      vpc: this.vpc, description: 'CEAP SageMaker jobs: HTTPS only; the subnets have no route to the internet', allowAllOutbound: false,
    });
    this.jobs.addEgressRule(ec2.Peer.anyIpv4(), ec2.Port.tcp(443), 'the interface endpoints and the S3 gateway, the only routes');
    this.jobs.addIngressRule(this.jobs, ec2.Port.allTcp(), 'containers of one job');
    this.jobs.addEgressRule(this.jobs, ec2.Port.allTcp(), 'containers of one job');
    const endpoints = new ec2.SecurityGroup(this, 'Endpoints', { vpc: this.vpc, description: 'CEAP SageMaker interface endpoints', allowAllOutbound: false });
    endpoints.addIngressRule(this.jobs, ec2.Port.tcp(443), 'CEAP SageMaker jobs');
    for (const name of SM_INTERFACE_ENDPOINTS) {
      this.vpc.addInterfaceEndpoint(`Endpoint-${name}`, {
        service: new ec2.InterfaceVpcEndpointAwsService(name), privateDnsEnabled: true, securityGroups: [endpoints], open: false,
      });
    }
    this.subnetIds.push(...this.vpc.isolatedSubnets.map((s) => s.subnetId));
    this.securityGroupIds.push(this.jobs.securityGroupId);
  }

  /** vpcConfig is the VpcConfig of a CreateTrainingJob, CreateModel or CreateProcessingJob request. */
  vpcConfig(): { Subnets: string[]; SecurityGroupIds: string[] } {
    return { Subnets: this.subnetIds, SecurityGroupIds: this.securityGroupIds };
  }
}
