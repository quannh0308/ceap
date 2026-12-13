import { http, HttpResponse, type HttpHandler } from 'msw';
import type { components } from '../api/schema';

type Proposal = components['schemas']['Proposal'];

export interface AgentState {
  enabled: boolean;
  proposals: Proposal[];
}

export function createAgentState(): AgentState {
  return { enabled: false, proposals: [] };
}

export function buildDemoProposal(itemId: string, subject: string): Proposal {
  return {
    itemId, kind: 'ConnectionDisabled', subject, cause: 'connection_failed', confidence: 'high', status: 'open', toolCalls: 3, costUsd: 0.0004,
    what: 'The webhook test for this program failed, so CEAP turned the webhook off.', why: 'The test call timed out after 5 seconds.',
    evidence: [`/programs/${subject}?tab=setup`], change: 'Check that the webhook URL is reachable, then run the connection test again.',
    effect: 'The webhook turns back on and asks are sent again.', createdAt: '2026-12-13T09:00:00Z',
  };
}

function readSettings(state: AgentState) {
  const decided = state.proposals.filter((p) => p.decidedBy);
  const accepted = decided.filter((p) => p.status === 'accepted').length;
  return {
    enabled: state.enabled, budgetUsd: 0.25, spentTodayUsd: 0.0004, decided30d: decided.length, accepted30d: accepted,
    ...(decided.length > 0 ? { acceptRate30d: accepted / decided.length } : {}),
  };
}

export function buildAgentHandlers(base: string, state: AgentState): HttpHandler[] {
  return [
    http.get(`${base}/proposals`, () => HttpResponse.json({ items: state.proposals, paused: false })),
    http.post(`${base}/proposals/:itemId/decision`, async ({ params, request }) => {
      const { decision } = (await request.json()) as { decision: 'accept' | 'dismiss' };
      const p = state.proposals.find((x) => x.itemId === params.itemId && x.status === 'open');
      if (!p) return HttpResponse.json({ code: 'conflict', message: 'the proposal is not open', details: [] }, { status: 409 });
      Object.assign(p, { status: decision === 'accept' ? 'accepted' : 'dismissed', decidedBy: 'demo@example.com', decidedAt: '2026-12-13T10:00:00Z' });
      return HttpResponse.json(p);
    }),
    http.get(`${base}/agent`, () => HttpResponse.json(readSettings(state))),
    http.put(`${base}/agent`, async ({ request }) => {
      state.enabled = ((await request.json()) as { enabled: boolean }).enabled;
      return HttpResponse.json(readSettings(state));
    }),
  ];
}
