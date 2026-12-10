import catalogSpec from '../../../programs/catalog-fill/program.yaml?raw';
import catalogGaps from '../../../programs/catalog-fill/gaps.sql?raw';
import reviewSpec from '../../../programs/review-request/program.yaml?raw';
import reviewGaps from '../../../programs/review-request/gaps.sql?raw';

export const demoTemplates: Record<string, { specYaml: string; gapsSql: string }> = {
  'catalog-fill': { specYaml: catalogSpec, gapsSql: catalogGaps },
  'review-request': { specYaml: reviewSpec, gapsSql: reviewGaps },
};
