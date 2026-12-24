import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export interface AppRolesProps {
  config: StageConfig;
}

/** AppRoles is the per-install roles of customer SageMaker apps, with network isolation and KMS grants. Lane A of milestone 51 builds it; until then it adds no resource. */
export class AppRoles extends Construct {
  constructor(scope: Construct, id: string, readonly props: AppRolesProps) {
    super(scope, id);
  }
}
