import cases from './testWork.cases.json';

const TEST_TITLES = ['Lane ', 'Fixture ', 'S50'];

/** isTestWork is CEAP's one test predicate, the same rule as the server's: a recipe, program, model, report or flow a
 * build made to test CEAP, whose id starts s50 or whose title names a lane or a fixture. Every list surface folds such
 * work away with it, and testWork.cases.json holds the cases both sides are tested against. */
export function isTestWork(id: string, title = ''): boolean {
  return /^s50/i.test(id) || TEST_TITLES.some((t) => title.startsWith(t));
}

export const TEST_WORK_CASES: { id: string; title: string; test: boolean }[] = cases;
