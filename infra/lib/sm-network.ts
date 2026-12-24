import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

/** The interface endpoints every SageMaker job, endpoint and app needs with no internet, plus the S3 gateway. */
export const SM_INTERFACE_ENDPOINTS = ['sagemaker.api', 'sagemaker.runtime', 'ecr.api', 'ecr.dkr', 'logs', 'sts', 'kms', 'bedrock-runtime'] as const;
export const SM_GATEWAY_ENDPOINTS = ['s3'] as const;
export const SM_ZONES = 2;

export interface SageMakerNetworkProps {
  config: StageConfig;
}

/**
 * SageMakerNetwork is the private network of CEAP's SageMaker jobs, endpoints and apps: private subnets in two zones,
 * the endpoints above and one security group, with no route to the internet. Lane S of milestone 51 builds it; until
 * then it adds no resource and its id lists are empty, so a job that needs them is refused before it starts.
 */
export class SageMakerNetwork extends Construct {
  readonly subnetIds: string[] = [];
  readonly securityGroupIds: string[] = [];

  constructor(scope: Construct, id: string, readonly props: SageMakerNetworkProps) {
    super(scope, id);
  }

  /** vpcConfig is the VpcConfig of a CreateTrainingJob, CreateModel or CreateProcessingJob request. */
  vpcConfig(): { Subnets: string[]; SecurityGroupIds: string[] } {
    return { Subnets: this.subnetIds, SecurityGroupIds: this.securityGroupIds };
  }
}
