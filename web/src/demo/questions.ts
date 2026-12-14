import type { components } from '../api/schema';

type Questions = components['schemas']['DatasetQuestions'];

type Question = Questions['questions'][number];

const QUESTIONS: Omit<Question, 'next'>[] = [
  {
    "kind": "concentration",
    "dataset": "online_retail_full",
    "columns": [
      "quantity"
    ],
    "question": "Why does quantity \"1\" hold 27.6% of online_retail_full rows, when quantity has 1057 values?",
    "finding": "27.6% of online_retail_full rows have quantity \"1\" (294,346 of 1,067,371 rows); an even spread would give 0.1%.",
    "score": 80.38230691221102,
    "support": 294346,
    "sql": "",
    "action": "explain",
    "chart": [
      {
        "label": "1",
        "value": 294346
      },
      {
        "label": "2",
        "value": 159960
      },
      {
        "label": "12",
        "value": 121745
      },
      {
        "label": "6",
        "value": 85299
      },
      {
        "label": "3",
        "value": 72638
      },
      {
        "label": "4",
        "value": 72382
      },
      {
        "label": "24",
        "value": 47036
      },
      {
        "label": "10",
        "value": 40956
      }
    ]
  },
  {
    "kind": "concentration",
    "dataset": "online_retail_full",
    "columns": [
      "country"
    ],
    "question": "Why does country \"United Kingdom\" hold 91.9% of online_retail_full rows, when country has 42 values?",
    "finding": "91.9% of online_retail_full rows have country \"United Kingdom\" (981,330 of 1,067,371 rows); an even spread would give 2.4%.",
    "score": 35.50165864329395,
    "support": 981330,
    "sql": "",
    "action": "explain",
    "chart": [
      {
        "label": "United Kingdom",
        "value": 981330
      },
      {
        "label": "EIRE",
        "value": 17866
      },
      {
        "label": "Germany",
        "value": 17624
      },
      {
        "label": "France",
        "value": 14330
      },
      {
        "label": "Netherlands",
        "value": 5140
      },
      {
        "label": "Spain",
        "value": 3811
      },
      {
        "label": "Switzerland",
        "value": 3189
      },
      {
        "label": "Belgium",
        "value": 3123
      }
    ]
  },
  {
    "kind": "outlier",
    "dataset": "online_retail_full",
    "columns": [
      "price"
    ],
    "question": "Which online_retail_full rows have price up to 38970.0, 8382x the average of 4.65?",
    "finding": "The largest price in online_retail_full is 38970.0; the average is 4.65.",
    "score": 9.381748798899713,
    "support": 1067371,
    "sql": "",
    "action": "check",
    "chart": []
  },
  {
    "kind": "outlier",
    "dataset": "online_retail_full",
    "columns": [
      "quantity"
    ],
    "question": "Which online_retail_full rows have quantity up to 80995, 8149x the average of 9.94?",
    "finding": "The largest quantity in online_retail_full is 80995; the average is 9.94.",
    "score": 9.149293428792706,
    "support": 1067371,
    "sql": "",
    "action": "check",
    "chart": []
  },
  {
    "kind": "skew",
    "dataset": "online_retail_full",
    "columns": [
      "customer_id"
    ],
    "question": "What makes the top 59 of 5,942 customer id values hold 17.1% of online_retail_full rows?",
    "finding": "The top 1% of customer id values (59 of 5,942) hold 17.1% of 824,364 rows in online_retail_full; the largest is 17841.",
    "score": 1.7118287552585993,
    "support": 141117,
    "sql": "SELECT max(c), sum(n), sum(CASE WHEN r <= greatest(1, c / 100) THEN n ELSE 0 END), max_by(k, n) FROM (SELECT k, n, row_number() OVER (ORDER BY n DESC) r, count(*) OVER () c FROM (SELECT CAST(\"customer_id\" AS varchar) k, count(*) n FROM (SELECT * FROM \"ds_online_retail_full\" WHERE _dataset_version = 1) a WHERE \"customer_id\" IS NOT NULL GROUP BY 1))",
    "action": "segment",
    "chart": []
  }
];

const DEMO_ROLES: Omit<NonNullable<Questions['roles']>[number], 'dataset'>[] = [
  { column: 'invoice', role: 'key', confidence: 1, source: 'rules' },
  { column: 'invoice_date', role: 'time', confidence: 0.95, source: 'rules' },
  { column: 'customer_id', role: 'person', confidence: 0.85, source: 'rules' },
  { column: 'stock_code', role: 'item', confidence: 0.85, source: 'rules' },
  { column: 'price', role: 'amount', confidence: 0.9, source: 'rules' },
  { column: 'description', role: 'text', confidence: 0.71, source: 'embedding' },
];

export function buildDemoQuestions(id: string, version: number, joined: string[] = []): Questions {
  const links: NonNullable<Questions['links']> = [{ dataset: 'retail_catalog', column: 'stock_code', overlap: 0.83, nameMatch: 0, source: joined.includes('retail_catalog') ? 'confirmed' : 'found' }];
  return {
    id, status: 'ready', minedAt: '2026-12-14T12:00:00Z', probes: 1, reads: [{ dataset: id, version }],
    questions: QUESTIONS.map((q) => ({ ...q, dataset: id, next: planDemoNext(q) })),
    roles: DEMO_ROLES.map((r) => ({ ...r, dataset: id })), links,
  };
}

function planDemoNext(q: Omit<Question, 'next'>): Question['next'] {
  if (q.kind === 'repeated_text') return { kind: 'request', label: `Ask the owner for the real ${q.columns.join(', ')}` };
  if (q.kind === 'outlier' || q.kind === 'spike') return { kind: 'check', label: `Review the checks of ${q.dataset}` };
  if (q.kind === 'repeat') return { kind: 'program', label: 'Start a program for the repeat customers', template: 'customer-value' };
  return { kind: 'program', label: 'Start a program from this', goal: `Look after the ${q.columns.join(', ')} values: ${q.finding}` };
}
