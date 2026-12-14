import { count } from '../../lib/format';
import type { Tone } from '../../ui/Chip';
import type { SuggestedAction } from './homeQueries';

export const WHO: Record<string, string> = { customers: 'Ask customers', source: 'Ask the data owner', ceap: 'CEAP does it' };

export const FIX_BY: Record<string, string> = { customers: 'Customers', source: 'Data owner', ceap: 'CEAP' };

export const STATES: Record<string, { label: string; tone: Tone }> = {
  suggested: { label: 'Suggested', tone: 'neutral' },
  running: { label: 'Running', tone: 'primary' },
  done: { label: 'Done', tone: 'success' },
  blocked: { label: 'Blocked', tone: 'warning' },
};

export const FILTERS: Record<string, string> = {
  all: 'All',
  no_review: 'No review',
  low_score: 'Low score',
  few_photos: 'Few photos',
  incomplete: 'Incomplete',
};

export const FLAGS: Record<string, { label: string; tone: Tone }> = {
  no_review: { label: 'No review', tone: 'warning' },
  low_score: { label: 'Low score', tone: 'error' },
  few_photos: { label: '1 photo', tone: 'warning' },
  incomplete: { label: 'Incomplete', tone: 'warning' },
};

export const SORTS: Record<string, string> = {
  units: 'Units sold',
  revenue: 'Revenue',
  reviews: 'Reviews',
  score: 'Score',
  no_review: 'Buyers with no review',
  completeness: 'Completeness',
};

const START_LABELS: Record<string, string> = {
  data_request: 'Send data request',
  status_columns: 'Turn on',
  check: 'Add a check',
  program: 'Set up',
};

export function startLabel(action: SuggestedAction, cadence = action.cadence ?? 'daily'): string {
  if (action.kind === 'campaign') return `Start ${cadence} campaign`;
  return START_LABELS[action.kind] ?? 'Start';
}

export function describeReach(action: SuggestedAction): string {
  return `${count(action.count)} ${action.unit}`;
}
