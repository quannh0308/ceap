import { STAGES } from './stages';

export interface RunState {
  mode: string;
  status: string;
}

export interface ProgressInput {
  healthy: boolean;
  datasetIds: string[];
  confirmedDatasetIds: string[];
  programIds: string[];
  runs: RunState[];
}

export interface StageProgress {
  stage: number;
  name: string;
  done: boolean;
}

export interface NextStep {
  stage: number;
  title: string;
  text: string;
  button: string;
  link: string;
}

const APPROVED = ['running', 'succeeded', 'failed'];

export function computeProgress(input: ProgressInput): StageProgress[] {
  const live = input.runs.filter((r) => r.mode === 'live');
  const done = [
    input.healthy,
    input.datasetIds.length > 0,
    input.confirmedDatasetIds.length > 0,
    input.programIds.length > 0,
    input.runs.some((r) => r.mode === 'dry_run' && r.status === 'succeeded'),
    live.length > 0,
    live.some((r) => APPROVED.includes(r.status)),
    live.some((r) => r.status === 'succeeded'),
  ];
  return STAGES.map((name, i) => ({ stage: i + 1, name, done: done[i] }));
}

const STEPS: Record<number, Omit<NextStep, 'stage' | 'link'>> = {
  1: { title: 'Next: check the deployment', text: 'The API did not answer. Check that the stacks are deployed and that you are signed in.', button: 'Reload' },
  2: { title: 'Next: connect your data', text: 'Upload a CSV file. CEAP stores it as a table, profiles every column, and asks the language model to propose the key, the time column and the columns with personal data.', button: 'Upload a dataset' },
  3: { title: 'Next: confirm what the columns mean', text: 'Check the proposed key, time column and personal data columns, fix anything wrong, then confirm.', button: 'Confirm the columns' },
  4: { title: 'Next: set a goal', text: 'A goal is a program: one YAML file that says which rows have a gap and which actions may close it. Start from a template.', button: 'Set a goal' },
  5: { title: 'Next: preview the program', text: 'A preview is a dry run. It counts the gaps and the actions CEAP would take, and changes nothing.', button: 'Open the preview' },
  6: { title: 'Next: connect the actions', text: 'Tell CEAP where to send asks and other actions, then start the first live run.', button: 'Connect actions' },
  7: { title: 'Next: approve the first live run', text: 'The first live run of each program version waits for a person to approve it.', button: 'Open the run' },
  8: { title: 'Next: read the results', text: 'The readout compares the treated rows with the holdout once outcomes arrive.', button: 'Open the results' },
};

const PROGRAM_PAGES: Record<number, string> = { 5: 'preview', 6: 'actions', 7: 'results', 8: 'results' };

function buildLink(stage: number, datasetId?: string, programId?: string): string {
  if (stage === 1) return '/';
  if (stage === 2) return '/datasets/new';
  if (stage === 3) return datasetId ? `/datasets/${datasetId}` : '/datasets';
  if (stage === 4 || !programId) return '/programs/new';
  return `/programs/${programId}/${PROGRAM_PAGES[stage]}`;
}

export function findNextStep(progress: StageProgress[], datasetId?: string, programId?: string): NextStep | null {
  const next = progress.find((p) => !p.done);
  if (!next) return null;
  return { stage: next.stage, ...STEPS[next.stage], link: buildLink(next.stage, datasetId, programId) };
}
