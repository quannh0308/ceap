import fc from 'fast-check';
import { isProblems, programToYaml, readBudget, writeBudget, yamlToProgram, type ProgramForm } from './programYaml';

const sample: ProgramForm = { program: 'catalog-fill', dataset: 'online_retail', holdout: 0.1, arbitration: { priority: 40, budget: { asks_per_owner_per_day: 20 } } };

test('round-trips a program', () => {
  expect(yamlToProgram(programToYaml(sample))).toEqual(sample);
});

test('round-trips any valid program form', () => {
  const value = fc.oneof(fc.string(), fc.integer(), fc.boolean(), fc.array(fc.string(), { maxLength: 3 }));
  const key = fc.string({ minLength: 1, maxLength: 8 }).filter((k) => !['program', 'dataset', '__proto__'].includes(k));
  fc.assert(
    fc.property(fc.string(), fc.string(), fc.dictionary(key, value), (program, dataset, extra) => {
      const form = { ...extra, program, dataset };
      expect(yamlToProgram(programToYaml(form))).toEqual(form);
    }),
  );
});

test.each([
  ['program: [', 'yaml'],
  ['- a', 'yaml'],
  ['program: x', 'dataset'],
  ['dataset: d', 'program'],
])('reports a problem for %s', (text, path) => {
  const out = yamlToProgram(text);
  expect(isProblems(out) && out.map((p) => p.path)).toContain(path);
});

test('reads and writes budgets', () => {
  expect(readBudget({ program: 'p', dataset: 'd' })).toEqual({});
  const next = writeBudget(sample, 'asks_per_owner_per_day', 5);
  expect(readBudget(next)).toEqual({ asks_per_owner_per_day: 5 });
  expect((next.arbitration as { priority: number }).priority).toBe(40);
});
