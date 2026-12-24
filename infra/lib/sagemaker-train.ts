import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export interface SageMakerTrainProps {
  config: StageConfig;
}

/** SageMakerTrain is the SageMaker training channel: source bundle, pinned images and cached bases. Lane S of milestone 51 builds it; until then it adds no resource. */
export class SageMakerTrain extends Construct {
  constructor(scope: Construct, id: string, readonly props: SageMakerTrainProps) {
    super(scope, id);
  }
}
