import catalogSpec from '../../../programs/catalog-fill/program.yaml?raw';
import catalogGaps from '../../../programs/catalog-fill/gaps.sql?raw';
import dataFixSpec from '../../../programs/data-fix/program.yaml?raw';
import dataFixGaps from '../../../programs/data-fix/gaps.sql?raw';
import fraudSpec from '../../../programs/fraud-check/program.yaml?raw';
import fraudGaps from '../../../programs/fraud-check/gaps.sql?raw';
import reviewSpec from '../../../programs/review-request/program.yaml?raw';
import reviewGaps from '../../../programs/review-request/gaps.sql?raw';

export const demoTemplates: Record<string, { specYaml: string; gapsSql: string }> = {
  'catalog-fill': { specYaml: catalogSpec, gapsSql: catalogGaps },
  'review-request': { specYaml: reviewSpec, gapsSql: reviewGaps },
  'fraud-check': { specYaml: fraudSpec, gapsSql: fraudGaps },
  'data-fix': { specYaml: dataFixSpec, gapsSql: dataFixGaps },
};
