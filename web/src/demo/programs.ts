import catalogSpec from '../../../apps/catalog-fill/template/program.yaml?raw';
import catalogGaps from '../../../apps/catalog-fill/template/gaps.sql?raw';
import dataFixSpec from '../../../apps/data-fix/template/program.yaml?raw';
import dataFixGaps from '../../../apps/data-fix/template/gaps.sql?raw';
import fraudSpec from '../../../apps/fraud-check/template/program.yaml?raw';
import fraudGaps from '../../../apps/fraud-check/template/gaps.sql?raw';
import reviewSpec from '../../../apps/review-request/template/program.yaml?raw';
import reviewGaps from '../../../apps/review-request/template/gaps.sql?raw';

export const demoTemplates: Record<string, { specYaml: string; gapsSql: string }> = {
  'catalog-fill': { specYaml: catalogSpec, gapsSql: catalogGaps },
  'review-request': { specYaml: reviewSpec, gapsSql: reviewGaps },
  'fraud-check': { specYaml: fraudSpec, gapsSql: fraudGaps },
  'data-fix': { specYaml: dataFixSpec, gapsSql: dataFixGaps },
};
