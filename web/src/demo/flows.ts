import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type Flows = components['schemas']['Flows'];
type Understood = components['schemas']['Understood'];

const ARN = 'arn:aws:states:REGION:ACCOUNT:execution:ceap-demo-ingest:EXAMPLE';

/** refusedRecipeFlow is a recipe flow whose last run CEAP refused. */
function refusedRecipeFlow(id: string): Flows['flows'][number] {
  return {
    id: 'recipe-train:club-renewal', kind: 'recipe-train', state: 'live', title: 'Learn which members renew: learn', drift: false, running: false, slower: false,
    link: `/data/${id}/recipes/club-renewal`, triggers: [{ words: 'Every Monday 02:00 UTC', enabled: true }],
    note: 'CEAP refused the last run: the train window has 12 positives and 40 negatives; it needs 500 of each. A scheduled run is refused again until the data holds enough examples.',
    steps: ['Read the data', 'Build the inputs', 'Say what it learns', 'Train a model', 'Check the model', 'Make it live'].map((name) => ({
      name, state: 'refused' as const, reason: 'CEAP refused the last run: the train window has 12 positives and 40 negatives; it needs 500 of each.',
    })),
  } as Flows['flows'][number];
}

export function buildDemoFlows(id: string): Flows {
  const at = '2026-12-16T14:02:00Z';
  return {
    id, moreProposed: 1, engineer: true,
    flows: [
      {
        id: 'new_data', kind: 'new_data', state: 'live', title: 'When new data lands', drift: false, running: false, slower: false, link: `/data/${id}#load-times`,
        triggers: [{ words: 'When you upload a file', enabled: true, resource: 'ceap-demo-upload' }, { words: 'When an import runs', enabled: true }],
        lastRun: { runId: 'version 3', at, result: 'succeeded', seconds: 540, source: 'version_item', execution: ARN },
        typical: { seconds: 480, runs: 3, source: 'version_item' },
        cost: { perRunUsd: 0.21, perMonthUsd: 0.63, source: 'gate', estimate: false },
        steps: ['Read the new file', 'Load the new version', 'Profile the columns', 'Check the data', 'Build the summary', 'Find questions to ask', 'Mark it ready'].map((name) => ({
          name, state: 'done' as const, typicalSeconds: name === 'Load the new version' ? 300 : undefined,
          engineer: { service: 'stepfunctions', resource: 'ceap-demo-ingest', states: [name.split(' ')[0]] },
        })),
      },
      {
        id: 'campaign:catalog-fill', kind: 'campaign', state: 'live', title: 'Weekly review', drift: false, running: false, slower: false,
        triggers: [{ words: 'Every Monday 09:00 UTC', enabled: true }], nextRun: '2026-12-21T09:00:00Z',
        lastRun: { runId: 'run-demo-1', at, result: 'awaiting_approval', source: 'run_record' },
        steps: [
          { name: 'Approve the run', state: 'waiting_for_you', needs: 'Approve the run before CEAP sends anything.', link: '/programs/catalog-fill' },
          { name: 'Find customers to ask', state: 'not_started' }, { name: 'Hold back 10% as control', state: 'not_started' },
          { name: 'Keep to the limits', state: 'not_started' }, { name: 'Send the ask', state: 'not_started' }, { name: 'Record results', state: 'not_started' },
        ],
      },
      {
        id: 'proposed:status-columns', kind: 'status_columns', state: 'proposed', title: 'Write status columns on every record', drift: false, running: false, slower: false,
        decision: 'Turn on in Actions', link: 'actions', firstSeconds: 90, triggers: [{ words: 'After each new version and each campaign run', enabled: true }],
        cost: { perRunUsd: 0.02, perMonthUsd: 0.08, source: 'estimate', estimate: true },
        steps: [{ name: 'Write quality flag, segment, next step', state: 'not_started' }, { name: 'Update the summary', state: 'not_started' }],
      },
      refusedRecipeFlow(id),
    ] as Flows['flows'],
  };
}

export function buildDemoUnderstood(id: string, rows: number): Understood {
  return {
    id, name: id, engineer: true,
    lanes: [
      { name: 'Your data', cards: [{ id: `t:${id}`, icon: 'document', title: 'Orders 2016-2018', line: `${rows.toLocaleString('en-US')} orders, events in time`, dashed: false, link: 'details/tables', engineer: { icon: 's3tables', names: [id] } }] },
      { name: 'What CEAP read', cards: [
        { id: 'c:story', icon: 'search', title: 'What the data says', line: '6 statements, 4 questions asked', dashed: false, link: '#story' },
        { id: 'c:quality', icon: 'search', title: 'Data quality', line: 'No finding blocks an answer', dashed: false, link: 'quality' },
      ] },
      { name: 'What CEAP can predict', cards: [{ id: 'm:low-score', icon: 'gear', title: 'Low score model', line: 'Scores each order, proposed', badge: 'GATE', dashed: true, link: 'brain' }] },
      { name: 'What CEAP proposes', cards: [{ id: 'p:count', icon: 'chat', title: '3 actions', line: 'In Actions', badge: 'PERSON', dashed: false, link: 'actions' }] },
    ],
    arrows: [{ from: `t:${id}`, to: 'c:story' }],
  };
}

/** buildDemoFindings is what the models found on the demo's order table: one passed group finder, the forecast skipped. */
export function buildDemoFindings(id: string): components['schemas']['ModelFindings'] {
  if (id !== 'olist_orders') return { id, items: [], skipped: [] };
  return {
    id, version: 1,
    items: [{ finder: 'segments', text: 'Three kinds of customers: one-time buyers, gift buyers and repeat buyers.', chip: 'Groups, stable 0.9', link: 'models/segments', version: 1,
      judge: { name: 'ari', value: 0.91, bar: 0.8, passed: true } }],
    skipped: [{ finder: 'forecast', reason: 'No forecast: the orders end in Oct 2018.' }],
  };
}

/** buildDemoModelPage is one demo finder page: the group finder passed, every other finder has not run. */
export function buildDemoModelPage(id: string, finder: components['schemas']['FinderName']): components['schemas']['ModelPage'] {
  const title = { forecast: 'Forecast', segments: 'Groups', anomalies: 'Unusual days', changes: 'What changed', ideas: 'Ideas tested' }[finder];
  if (id !== 'olist_orders' || finder !== 'segments') {
    return { id, finder, title, version: 1, found: [], runs: [], older: [], hidden: finder === 'forecast' ? 'No forecast: the orders end in Oct 2018.' : 'Not run yet on version 1. The models run on their own after each load.' };
  }
  return {
    id, finder, title, version: 1, older: [],
    judge: { name: 'ari', value: 0.91, bar: 0.8, passed: true },
    check: 'The check: group stability (the same groups when the data is split) is 0.91; the bar is 0.80. It passed, so the result shows on the Summary.',
    found: [{ text: 'One-time buyers: 61,200 customers.' }, { text: 'Gift buyers: 21,400 customers.' }, { text: 'Repeat buyers: 13,500 customers.' }],
    runs: [{ finder, version: 1, runId: 'demo-1', state: 'succeeded', endedAt: '2026-12-19T04:10:00Z', judge: { name: 'ari', value: 0.91, bar: 0.8, passed: true } }],
  };
}

export function buildFlowHandlers(base: string, rowsOf: (id: string) => number | undefined): HttpHandler[] {
  return [
    http.get(`${base}/families/:id/flows`, ({ params }) => HttpResponse.json(buildDemoFlows(String(params.id)))),
    http.get(`${base}/families/:id/findings`, ({ params }) => HttpResponse.json(buildDemoFindings(String(params.id)))),
    http.get(`${base}/families/:id/models/:finder`, ({ params }) =>
      HttpResponse.json(buildDemoModelPage(String(params.id), String(params.finder) as components['schemas']['FinderName']))),
    http.get(`${base}/families/:id/peak-replay`, () => HttpResponse.json({ state: 'none', label: 'replay, not a test' })),
    http.get(`${base}/families/:id/hypotheses`, ({ params }) => HttpResponse.json({ id: String(params.id), items: [], novelHeld: 0 })),
    http.get(`${base}/families/:id/understood`, ({ params }) => HttpResponse.json(buildDemoUnderstood(String(params.id), rowsOf(String(params.id)) ?? 0))),
  ];
}
