import { count, percent } from '../../lib/format';
import type { Tone } from '../../ui/Chip';
import type { DataHome, SuggestedAction } from './homeQueries';

export const WHO: Record<string, string> = { customers: 'Ask customers', source: 'Ask the data owner', ceap: 'CEAP does it' };

export function nameWho(action: { by: string; kind: string }): string {
  return action.kind === 'check' ? 'Watch it' : WHO[action.by] ?? action.by;
}

export const FIX_BY: Record<string, string> = { customers: 'Customers', source: 'Data owner', ceap: 'CEAP' };

export const SEVERITY: Record<string, { label: string; tone: Tone; hint: string }> = {
  high: { label: 'High', tone: 'error', hint: 'Key dates, contacts and ids: other steps need them' },
  medium: { label: 'Medium', tone: 'warning', hint: 'Useful details that make the data better' },
  low: { label: 'Low', tone: 'neutral', hint: 'Optional text people often leave out' },
};

type Issue = DataHome['quality']['issues'][number];

/** describeIssueShare says an issue's count and, when it counts a table's rows, its denominator and share: "782,812 of
 * 1,056,320 transactions (74.1%)". An issue with no rows and no share, such as one on
 * CEAP's own work, shows its count alone. */
export function describeIssueShare(i: Issue): string {
  if (!i.of && !i.share) return `${count(i.count)} ${i.unit}`;
  const of = i.of ? ` of ${count(i.of)}` : '';
  return `${count(i.count)}${of} ${i.unit} (${percent(i.share)})`;
}

export function lacksContact(actions: SuggestedAction[]): boolean {
  return actions.some((a) => a.id === 'request-contact' && a.state !== 'done');
}

export function describeFix(fixBy: string, noContact: boolean): string {
  const who = FIX_BY[fixBy] ?? fixBy;
  return fixBy === 'customers' && noContact ? `${who}, once a contact column exists` : who;
}

export const STATES: Record<string, { label: string; tone: Tone }> = {
  suggested: { label: 'Suggested', tone: 'neutral' },
  running: { label: 'Running', tone: 'primary' },
  done: { label: 'Done', tone: 'success' },
  blocked: { label: "Can't start yet", tone: 'warning' },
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
  contact: 'Ask for a contact column',
  check: 'Add a check',
  program: 'Set up',
};

export function startLabel(action: SuggestedAction, cadence = action.cadence ?? 'daily'): string {
  if (action.kind === 'campaign') return `Start ${cadence} campaign`;
  if (action.id === 'request-contact') return START_LABELS.contact;
  return START_LABELS[action.kind] ?? 'Start';
}

export function describeReach(action: SuggestedAction): string {
  return `${count(action.count)} ${action.unit}`;
}
