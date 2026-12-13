import type { components } from '../api/schema';
import { buildPaysimInsights } from './paysim';

type Insights = components['schemas']['DatasetInsights'];
type Finding = components['schemas']['Finding'];

const ROWS = 1_067_371;

function finding(checkId: string, failing: number, sentence: string, fit: Finding['fit'], example: Record<string, string>, previous: number | null = null, fillable: number | null = null): Finding {
  const [kind, column] = checkId.split(':');
  return { checkId, kind: kind as Finding['kind'], column, explain: sentence, sentence, source: 'built_in', failing, share: failing / ROWS, examples: [example], previous, fit, fillable };
}

const CANCEL = 'An invoice that starts with C is a cancellation, and cancellations carry negative quantities.';

export const retailFullInsights: Insights = {
  id: 'online_retail_full',
  version: 1,
  summary: 'Product lines of invoices from an online gift shop, Dec 2009 to Dec 2011.',
  roles: { entityKey: ['stock_code'], timeColumn: 'invoice_date', personalData: ['customer_id'] },
  checksRun: 14,
  story: {
    source: 'llm',
    about: [
      'Each row is one product line on an invoice of an online gift shop: 1,067,371 lines from Dec 2009 to Dec 2011, sold to customers in 42 countries.',
      'A line says which product was sold, how many, at what price and when; most buyers are shops that resell the gifts.',
    ],
    goodFor: [
      'Fill the 4,382 missing descriptions from other rows with the same stock code (catalog-fill).',
      'Send the 5 rows with a negative price to the owner of the data to fix (data-fix).',
    ],
    needs: [
      '4,382 product lines have no description.',
      "About 1 in 4 product lines (243,007) has no customer, so CEAP can't ask anyone about those.",
      '19,500 product lines are cancellations (the invoice starts with C) and show negative quantities, which is expected.',
    ],
  },
  findings: [
    finding('not_empty:customer_id', 243_007, '243,007 product lines have no customer.', { kind: 'explain', label: 'Explain only', reason: 'With no customer there is no one to ask, so CEAP leaves these rows out of programs that ask people.' }, { customer_id: '(personal data)', stock_code: '21733' }),
    finding('volume:invoice_date', 48_853, '48,853 product lines fall on days with an unusual number of product lines.', { kind: 'explain', label: 'Explain only', reason: 'Busy and quiet days are real; check them before you trust daily counts.' }, { invoice_date: '2009-12-05 10:11:00' }),
    finding('non_negative:quantity', 22_950, '22,950 product lines have a negative quantity.', { kind: 'expected', label: 'Expected', reason: CANCEL }, { quantity: '-12' }),
    finding('pattern:invoice', 19_500, '19,500 product lines have an invoice shaped unlike the others, such as C489449.', { kind: 'expected', label: 'Expected', reason: CANCEL }, { invoice: 'C489449' }),
    finding('pattern:stock_code', 7_465, '7,465 product lines have a stock code shaped unlike the others, such as POST.', { kind: 'explain', label: 'Explain only', reason: 'Values such as POST look like fees or notes, not the usual stock code; mark them as expected or leave them out of programs.' }, { stock_code: 'POST' }),
    finding('not_empty:description', 4_382, '4,382 product lines have no description.', { kind: 'auto_fill', label: 'Auto-fill', template: 'catalog-fill', goal: 'Fill the missing description of product lines', reason: 'CEAP can fill about 86% of these from other rows of the same stock code.' }, { description: '', stock_code: '21646' }, null, 0.86),
    finding('non_negative:price', 5, '5 product lines have a negative price.', { kind: 'fix', label: 'Fix', goal: 'Fix the negative price values', reason: 'A negative price is usually an entry or load error; a data-fix program can correct or hold it.' }, { price: '-53594.36' }),
  ],
};

export function buildDemoInsights(id: string, version: number): Insights {
  if (id === 'online_retail_full') return retailFullInsights;
  if (id === 'paysim') return buildPaysimInsights();
  return { id, version, summary: '', roles: { entityKey: [], personalData: [] }, checksRun: 0, findings: [], story: { source: 'rules', about: [], goodFor: [], needs: [] } };
}
