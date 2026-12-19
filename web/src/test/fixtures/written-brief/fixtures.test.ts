import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import type { components } from '../../../api/schema';

type WrittenBrief = components['schemas']['WrittenBrief'];

const dir = join(__dirname);
const families = ['nyc_yellow', 'card_history', 'paysim_full', 'telco_subscribers', 'fin_account', 'hdfs_1b'];

test('the six proof briefs are fixtures in the API shape, with no account id', () => {
  expect(readdirSync(dir).filter((f) => f.endsWith('.json')).sort()).toEqual(families.map((f) => `${f}.json`).sort());
  for (const f of families) {
    const raw = readFileSync(join(dir, `${f}.json`), 'utf8');
    expect(raw).not.toMatch(/\d{12}/);
    const b = JSON.parse(raw) as WrittenBrief;
    const required: (keyof WrittenBrief)[] = ['id', 'main', 'state', 'writtenAt', 'stale', 'analysed', 'learnt', 'built', 'runs', 'cost', 'suggests'];
    for (const k of required) expect(b[k]).toBeDefined();
    expect(['picked', 'owner', 'other', 'not_recognised']).toContain(b.analysed.domain.state);
    expect(b.learnt.length).toBeGreaterThan(0);
  }
});
