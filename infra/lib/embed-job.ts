import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export interface EmbedJobProps {
  config: StageConfig;
}

/** EmbedJob is the embedding job: InvokeModel, batch inference and async invoke, cached by content hash. Lane E of milestone 51 builds it; until then it adds no resource. */
export class EmbedJob extends Construct {
  constructor(scope: Construct, id: string, readonly props: EmbedJobProps) {
    super(scope, id);
  }
}
