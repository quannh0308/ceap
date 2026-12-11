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

function readProgramId(path: string): string | null {
  const match = /^\/programs\/([^/]+)\/(preview|actions|results)/.exec(path);
  return match ? match[1] : null;
}

const PROGRAM_PAGES: Record<number, string> = { 5: 'preview', 6: 'actions', 7: 'results', 8: 'results' };

function readDatasetId(path: string): string | null {
  const match = /^\/datasets\/([^/]+)$/.exec(path);
  return match && match[1] !== 'new' ? match[1] : null;
}

function buildDatasetLink(path: string, newestDataset?: string): string {
  const id = readDatasetId(path) ?? newestDataset;
  return id ? `/datasets/${id}` : '/datasets';
}

export function buildStageLink(stage: number, path: string, newestDataset?: string): string {
  if (stage === 1) return '/';
  if (stage === 2) return '/datasets/new';
  if (stage === 3) return buildDatasetLink(path, newestDataset);
  const programId = readProgramId(path);
  if (stage === 4 || programId === null) return '/programs';
  return `/programs/${programId}/${PROGRAM_PAGES[stage]}`;
}
