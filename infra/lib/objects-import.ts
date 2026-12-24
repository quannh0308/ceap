import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export interface ObjectsImportProps {
  config: StageConfig;
}

/** ObjectsImport is the object set import: manifest, segment rows or a listing, probes and the data version. Lane K of milestone 51 builds it; until then it adds no resource. */
export class ObjectsImport extends Construct {
  constructor(scope: Construct, id: string, readonly props: ObjectsImportProps) {
    super(scope, id);
  }
}
