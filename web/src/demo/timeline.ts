import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type Timeline = components['schemas']['DatasetTimeline'];
type Step = components['schemas']['TimelineStep'];

const START = Date.parse('2026-12-10T09:00:00Z');

const DEMO_STEPS: [Step['step'], string, Step['trigger'], number, number][] = [
  ['upload', 'Upload received', 'upload', 0, 40],
  ['ingest', 'Load the rows', 'upload', 60, 240],
  ['profile', 'Profile each column', 'upload', 240, 380],
  ['reading', 'Read what each column means', 'upload', 380, 395],
  ['accept', 'Accept the reading', 'ceap', 395, 395],
  ['checks', 'Check the data', 'upload', 400, 520],
  ['cube', 'Build the summary table', 'upload', 700, 1000],
  ['story', 'Tell the data story', 'upload', 1000, 1010],
  ['questions', 'Ask the first questions', 'event', 1010, 1060],
  ['models', 'Run the models', 'event', 1020, 2300],
  ['brief', 'Write the brief', 'event', 2300, 2340],
];

/** buildDemoTimeline is an invented first load that CEAP understood on its own in 39 min. */
export function buildDemoTimeline(id: string, version: number): Timeline {
  const at = (s: number) => new Date(START + s * 1000).toISOString().replace('.000Z', 'Z');
  return {
    id, version, state: 'understood', words: 'From upload to understood: 39 min', seconds: 2340, uploadedAt: at(0), understoodAt: at(2340),
    steps: DEMO_STEPS.map(([step, name, trigger, from, to]) => ({ step, name, trigger, state: 'done', startedAt: at(from), endedAt: at(to), seconds: to - from })),
  };
}

export function buildTimelineHandlers(base: string, versionOf: (id: string) => number | undefined): HttpHandler[] {
  return [
    http.get(`${base}/datasets/:id/timeline`, ({ params }) => {
      const version = versionOf(String(params.id));
      return version ? HttpResponse.json(buildDemoTimeline(String(params.id), version)) : HttpResponse.json({ code: 'not_found', message: 'no such dataset' }, { status: 404 });
    }),
  ];
}
