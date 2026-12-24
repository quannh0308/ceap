import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export interface EndpointsProps {
  config: StageConfig;
}

/** Endpoints is the endpoint lifecycle of SageMaker-served versions, with rollback alarms. Lane V of milestone 51 builds it; until then it adds no resource. */
export class Endpoints extends Construct {
  constructor(scope: Construct, id: string, readonly props: EndpointsProps) {
    super(scope, id);
  }
}
