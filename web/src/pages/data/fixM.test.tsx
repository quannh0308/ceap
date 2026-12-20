import type { Finding } from '../DatasetStory';
import type { ModelRow } from '../work/docQueries';
import { addModelData } from '../work/GoTo';
import { nameWho } from './homeWords';
import { describeSpan, listEvidence, type OutcomeCard } from './outcomeWords';
import { listOtherFixes } from './Quality';
import { nameField } from './Readings';

const model = (name: string, family: string): ModelRow => ({ ref: `${name}@${family}`, name, outcome: `${name} outcome`, family, verdict: 'Not used', link: `/data/${family}/brain` } as ModelRow);

test('a word that names a model finds the data the model learns from', () => {
  const rows = [model('Taxi tip', 'nyc_yellow'), model('Taxi tip', 'tlc_slice'), model('Fraud', 'card_history')];
  const hits = addModelData([{ kind: 'dataset', id: 'taxi_zones', label: 'taxi_zones', to: '/data/taxi_zones' }], rows, 'taxi', ['taxi_zones', 'nyc_yellow', 'tlc_slice', 'card_history']);
  expect(hits.map((h) => h.id)).toEqual(['taxi_zones', 'nyc_yellow', 'tlc_slice']);
});

test('a watch reads as a watch, not as a request to the data owner', () => {
  expect(nameWho({ by: 'source', kind: 'check' })).toBe('Watch it');
  expect(nameWho({ by: 'source', kind: 'data_request' })).toBe('Ask the data owner');
});

test('a scan that found no rows offers no fix', () => {
  const skipped = { checkId: 'anomaly:rows', kind: 'anomaly', column: '', explain: 'skipped', source: 'learned', failing: 0, share: 0, examples: [], fit: { kind: 'hold', label: 'Hold', reason: 'r', goal: 'Hold them' } } as Finding;
  expect(listOtherFixes([], [[skipped]], ['card_history'])).toEqual([]);
});

test('a field reads in words with its table', () => {
  expect(nameField('nyc_yellow', 'airport_fee')).toBe('Airport fee in NYC Yellow');
  expect(nameField('nyc_yellow', 'store_and_fwd_flag')).toBe('Stored-and-sent flag in NYC Yellow');
});

test('a window in steps shows its span, and the evidence names no spec number', () => {
  expect(describeSpan({ window: 'train', positives: 1, negatives: 2, span: 'steps before 281 (days 1 to 12)' } as never)).toBe('steps before 281 (days 1 to 12)');
  const rows = listEvidence({ leakage: ['tip_amount', 'total_amount'], limits: ['outcome models are left out of the 40c slices and the 40d memos in 44: both read shop columns'] } as OutcomeCard);
  expect(rows[0]).toEqual(['Left out as leakage', 'tip, total paid']);
  expect(rows.at(-1)?.[1]).not.toMatch(/\d/);
});
