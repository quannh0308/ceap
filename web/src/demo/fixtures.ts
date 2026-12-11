import type { components } from '../api/schema';

type Dataset = components['schemas']['Dataset'];
type ColumnProfile = components['schemas']['ColumnProfile'];

export const DEMO_STARTED = '2026-12-10T09:00:00Z';

function buildColumn(name: string, type: string, sample: string | null, masked = false): ColumnProfile {
  return {
    name,
    type,
    rowCount: 3000,
    nullCount: 0,
    nonNullCount: 3000,
    distinctCount: 120,
    min: masked ? null : sample,
    max: masked ? null : sample,
    mean: null,
    topValues: masked || sample === null ? null : [{ value: sample, count: 12 }],
    masked,
  };
}

export const demoColumns: Record<string, ColumnProfile[]> = {
  online_retail: [
    buildColumn('Invoice', 'string', '489435'),
    buildColumn('StockCode', 'string', '22142'),
    buildColumn('Description', 'string', 'ZINC LACE BOX'),
    buildColumn('Quantity', 'bigint', '3'),
    buildColumn('InvoiceDate', 'timestamp', '2010-12-01 08:12:00'),
    buildColumn('Customer ID', 'string', null, true),
  ],
  olist_orders: [
    buildColumn('order_id', 'string', '46a03e9baf1eca1ca00b74f803e6c785'),
    buildColumn('customer_id', 'string', null, true),
    buildColumn('order_status', 'string', 'delivered'),
    buildColumn('order_purchase_timestamp', 'timestamp', '2017-06-29 03:43:24'),
    buildColumn('review_score', 'bigint', '5'),
  ],
};

function buildDataset(id: string, key: string, time: string, pii: string, meanings: Record<string, string>): Dataset {
  return {
    id,
    version: 1,
    status: 'READY',
    table: `ceap.ds_${id}`,
    rowCount: 3000,
    columnCount: demoColumns[id].length,
    reason: null,
    schema: {
      status: 'PROPOSED',
      source: 'llm',
      entityKey: [key],
      timeColumn: time,
      piiColumns: [pii],
      meanings,
      reasons: [],
      suggestedKey: [key],
      confirmedBy: null,
      confirmedAt: null,
    },
  };
}

export function buildDemoDatasets(): Record<string, Dataset> {
  return {
    online_retail: buildDataset('online_retail', 'StockCode', 'InvoiceDate', 'Customer ID', { StockCode: 'product code', Description: 'product name' }),
    olist_orders: buildDataset('olist_orders', 'order_id', 'order_purchase_timestamp', 'customer_id', { review_score: 'stars from 1 to 5' }),
  };
}
