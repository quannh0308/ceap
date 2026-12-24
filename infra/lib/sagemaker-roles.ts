import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export interface SageMakerRolesProps {
  config: StageConfig;
}

/** SageMakerRoles is the SageMaker permissions boundary, the family role broker and its KMS grants. Lane S of milestone 51 builds it; until then it adds no resource. */
export class SageMakerRoles extends Construct {
  constructor(scope: Construct, id: string, readonly props: SageMakerRolesProps) {
    super(scope, id);
  }
}
