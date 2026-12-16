import type { components } from '../api/schema';
import { buildPaysimReadout } from './paysim';

type Readout = components['schemas']['Readout'];

export function buildDemoReadout(programId: string): Readout {
  if (programId === 'fraud-check') return buildPaysimReadout();
  return {
    programId,
    window: { from: '2026-11-10', to: '2026-12-09' },
    metric: programId === 'catalog-fill' ? 'description_present_and_correct' : 'answered',
    status: 'ok',
    arms: { treated: { outcomes: 900, successes: 414, rate: 0.46 }, holdout: { outcomes: 100, successes: 31, rate: 0.31 } },
    uplift: { abs: 0.15, ci95: [0.06, 0.24] },
    kinds: [{ kind: 'ask', executed: 640, successRate: 0.38 }, { kind: 'auto_fill', executed: 260, successRate: 0.66 }],
    autofill: { maskedAccuracy: 0.93, checked: 200, expectedCorrectRate: 0.91 },
    budget: [{ key: 'asks_per_owner_per_day', used: 580, deferred: 60 }],
    holdoutShare: { target: 0.1, actual: 0.1 },
    replayed: false,
    replayAuc: null,
    organicFactor: null,
    warnings: [],
    ...(programId === 'review-request' ? { model: { championVersion: 2, offlineGainAtBudget: 1.8, k: 1000, modelValue: 412, ruleValue: 300, replayed: false } } : {}),
  };
}
