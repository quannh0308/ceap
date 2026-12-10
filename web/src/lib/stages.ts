export const STAGES = ['Deploy', 'Connect data', 'Confirm meaning', 'Set a goal', 'Preview', 'Connect actions', 'Approve', 'Results'];

const RULES: [RegExp, number][] = [
  [/^\/runs\//, 7],
  [/^\/programs\/[^/]+\/results/, 8],
  [/^\/programs\/[^/]+\/actions/, 6],
  [/^\/programs\/[^/]+\/preview/, 5],
  [/^\/programs/, 4],
  [/^\/datasets\/new/, 2],
  [/^\/datasets\/[^/]+/, 3],
  [/^\/datasets/, 2],
];

export function findStage(path: string): number | null {
  if (path === '/') return 1;
  const rule = RULES.find(([pattern]) => pattern.test(path));
  return rule ? rule[1] : null;
}
