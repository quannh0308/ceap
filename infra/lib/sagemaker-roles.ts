import * as lambda from 'aws-cdk-lib/aws-lambda';
import { Construct } from 'constructs';
import { SageMakerTrain } from './sagemaker-train';
import { SageMakerNetwork } from './sm-network';
import { StageConfig } from './stage-config';

export interface SageMakerRolesProps {
  config: StageConfig;
  train?: SageMakerTrain;
  network?: SageMakerNetwork;
  blockRun?: lambda.IFunction;
}

/** SageMakerRoles is the SageMaker permissions boundary, the family role broker and its KMS grants. Lane S of milestone 51 builds it; until then it adds no resource. */
export class SageMakerRoles extends Construct {
  constructor(scope: Construct, id: string, readonly props: SageMakerRolesProps) {
    super(scope, id);
  }
}
